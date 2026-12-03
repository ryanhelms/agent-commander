package actions

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// WalkManagedChatText reads one published, reply-requested attachment as
// bounded UTF-8 pages. Every delivered block is checked against the local
// index built from the entire signed attachment.
func WalkManagedChatText(ctx context.Context, cfg Config, resource, peer, id string, offset int64, pageBytes int, visit func(start, end int64, text string) error) error {
	if offset < 0 || pageBytes < utf8.UTFMax || pageBytes > ManagedChatTextLimit || visit == nil {
		return ErrInvalid
	}
	live, err := readMailbox(chatPath(cfg, resource))
	if err != nil {
		return err
	}
	note, err := findChatMailboxNote(chatPath(cfg, resource), peer, id, live.Messages)
	if err != nil {
		return err
	}
	if note.Attachment == nil || note.Attachment.Size < 1 || offset > note.Attachment.Size ||
		!chatFileExpectsReply(cfg, resource, peer, note) {
		return ErrInvalid
	}
	dir := chatFileDir(cfg, resource, peer, note.MessageID)
	body, err := os.Open(filepath.Join(dir, "body"))
	if err != nil {
		return err
	}
	defer body.Close()
	index, err := openManagedChatBlockIndex(ctx, dir, body, *note.Attachment)
	if err != nil {
		return err
	}
	defer index.Close()
	verified := &managedChatBlockReader{body: body, index: index, size: note.Attachment.Size, offset: offset}
	reader := bufio.NewReader(verified)
	if offset < note.Attachment.Size {
		first, err := reader.Peek(1)
		if err != nil {
			return err
		}
		if !utf8.RuneStart(first[0]) {
			return ErrInvalid
		}
	}
	var page strings.Builder
	pageStart := offset
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		r, size, err := reader.ReadRune()
		if errors.Is(err, io.EOF) {
			if page.Len() != 0 {
				return visit(pageStart, offset, page.String())
			}
			return nil
		}
		if err != nil {
			return err
		}
		if page.Len()+size > pageBytes {
			if err := visit(pageStart, offset, page.String()); err != nil {
				return err
			}
			pageStart = offset
			page.Reset()
		}
		page.WriteRune(r)
		offset += int64(size)
	}
}

const managedChatBlockBytes = 4 << 10
const managedChatIndexBatchBlocks = 64

type managedChatBlockReader struct {
	body, index  *os.File
	size, offset int64
	block        []byte
}

func (r *managedChatBlockReader) Read(out []byte) (int, error) {
	if r.offset >= r.size {
		return 0, io.EOF
	}
	if len(r.block) == 0 {
		index := r.offset / managedChatBlockBytes
		start := index * managedChatBlockBytes
		block := make([]byte, min(int64(managedChatBlockBytes), r.size-start))
		var expected [sha256.Size]byte
		if _, err := r.index.ReadAt(expected[:], index*sha256.Size); err != nil {
			return 0, ErrUnavailable
		}
		if _, err := r.body.ReadAt(block, start); err != nil {
			return 0, ErrUnavailable
		}
		if sha256.Sum256(block) != expected {
			return 0, ErrInvalid
		}
		r.block = block[r.offset-start:]
	}
	n := copy(out, r.block)
	r.block = r.block[n:]
	r.offset += int64(n)
	return n, nil
}

// The index is published as a whole only after the full-body signed digest
// and UTF-8 checks succeed. Thereafter each range needs only its own blocks.
func openManagedChatBlockIndex(ctx context.Context, dir string, body *os.File, attachment ChatAttachment) (*os.File, error) {
	path := filepath.Join(dir, "text-blocks-v1-"+attachment.SHA256)
	count := (attachment.Size-1)/managedChatBlockBytes + 1
	open := func() (*os.File, error) {
		index, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		info, err := index.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() != count*sha256.Size {
			index.Close()
			return nil, ErrUnavailable
		}
		return index, nil
	}
	// The receiving helper serializes these calls for its receiver. Build
	// at most one batch before yielding the scheduling pass to other topics.
	stamp, err := chatFileBodyStamp(body, attachment.Size)
	if err != nil {
		return nil, err
	}
	if existing, err := open(); err == nil || !errors.Is(err, os.ErrNotExist) {
		return existing, err
	}
	done, err := advanceManagedChatBlockIndex(ctx, path, body, attachment, stamp, managedChatIndexBatchBlocks)
	if err != nil {
		return nil, err
	}
	if !done {
		return nil, ErrUnavailable
	}
	return open()
}

type managedChatIndexProgress struct {
	Body        chatFileStamp
	Blocks      int64
	DigestState []byte
	UTF8Tail    []byte
	NonSpace    bool
}

// The partial index is private and is never consulted by the reader. It
// becomes readable only after the signed whole-body digest has matched.
func advanceManagedChatBlockIndex(ctx context.Context, path string, body *os.File, attachment ChatAttachment, stamp chatFileStamp, batchBlocks int64) (bool, error) {
	stagePath, progressPath := path+".partial", path+".progress"
	stage, err := os.OpenFile(stagePath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return false, err
	}
	defer stage.Close()
	reset := func() {
		_ = os.Remove(stagePath)
		_ = os.Remove(progressPath)
	}
	digest := sha256.New()
	progress := managedChatIndexProgress{Body: stamp}
	var saved managedChatIndexProgress
	blocks := (attachment.Size-1)/managedChatBlockBytes + 1
	if raw, err := os.ReadFile(progressPath); err == nil && strict(raw, &saved) == nil &&
		saved.Body == stamp && saved.Blocks > 0 && saved.Blocks < blocks && len(saved.UTF8Tail) < utf8.UTFMax {
		if info, err := stage.Stat(); err == nil && info.Size() >= saved.Blocks*sha256.Size &&
			digest.(encoding.BinaryUnmarshaler).UnmarshalBinary(saved.DigestState) == nil {
			progress = saved
		} else {
			digest.Reset()
		}
	}
	buffer := make([]byte, managedChatBlockBytes+utf8.UTFMax)
	for end := min(blocks, progress.Blocks+batchBlocks); progress.Blocks < end; progress.Blocks++ {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		offset := progress.Blocks * managedChatBlockBytes
		tailBytes := copy(buffer, progress.UTF8Tail)
		size := int(min(int64(managedChatBlockBytes), attachment.Size-offset))
		block := buffer[tailBytes : tailBytes+size]
		if _, err := body.ReadAt(block, offset); err != nil {
			return false, ErrUnavailable
		}
		_, _ = digest.Write(block)
		sum := sha256.Sum256(block)
		if _, err := stage.WriteAt(sum[:], progress.Blocks*sha256.Size); err != nil {
			return false, err
		}
		remaining := buffer[:tailBytes+size]
		for len(remaining) > 0 && utf8.FullRune(remaining) {
			r, n := utf8.DecodeRune(remaining)
			if r == 0 || (r == utf8.RuneError && n == 1) {
				reset()
				return false, ErrInvalid
			}
			if !progress.NonSpace {
				progress.NonSpace = !unicode.IsSpace(r)
			}
			remaining = remaining[n:]
		}
		progress.UTF8Tail = append(progress.UTF8Tail[:0], remaining...)
	}
	current, err := chatFileBodyStamp(body, attachment.Size)
	if err != nil || current != stamp {
		reset()
		return false, ErrUnavailable
	}
	if err := stage.Truncate(progress.Blocks * sha256.Size); err != nil {
		return false, err
	}
	if err := stage.Sync(); err != nil {
		return false, err
	}
	if progress.Blocks == blocks {
		if len(progress.UTF8Tail) > 0 || !progress.NonSpace || hex.EncodeToString(digest.Sum(nil)) != attachment.SHA256 {
			reset()
			return false, ErrInvalid
		}
		if err := os.Rename(stagePath, path); err != nil {
			return false, err
		}
		_ = os.Remove(progressPath)
		return true, nil
	}
	progress.DigestState, err = digest.(encoding.BinaryMarshaler).MarshalBinary()
	if err != nil {
		return false, err
	}
	return false, save(progressPath, progress)
}
