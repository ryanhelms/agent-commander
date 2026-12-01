package actions

import (
	"context"
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

const chatExportBatchBytes = 16 << 20

type ChatFileExport struct {
	Path          string `json:"path"`
	Size          int64  `json:"size"`
	SHA256        string `json:"sha256"`
	NextOffset    int64  `json:"nextOffset"`
	VerifiedBytes int64  `json:"verifiedBytes"`
	Complete      bool   `json:"complete"`
	Verified      bool   `json:"verified"`
}

type chatExportCheckpoint struct {
	Offset       int64
	VerifyOffset int64
	DigestState  []byte
}

// ExportChatFile advances an owner-local save by one bounded batch. The peer
// and mailbox are supplied by the active local binding, never by the caller.
func ExportChatFile(ctx context.Context, cfg Config, resource, peer, id, path, expectedSHA256 string, batchBytes int64) (ChatFileExport, error) {
	var result ChatFileExport
	if !filepath.IsAbs(path) || batchBytes < 1 || batchBytes > chatExportBatchBytes {
		return result, ErrInvalid
	}
	note, err := FindChatNote(ctx, cfg, resource, peer, id)
	if err != nil {
		return result, err
	}
	if note.Attachment == nil {
		return result, ErrDenied
	}
	if expectedSHA256 != "" && expectedSHA256 != note.Attachment.SHA256 {
		return result, errors.New("the AC Chat attachment did not match the expected SHA-256")
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return result, err
	}
	target := filepath.Join(parent, filepath.Base(path))
	bucket := sha256.Sum256([]byte(target))[0]
	dir := filepath.Join(cfg.StateDir, "chat-export-locks")
	if err := privateDir(dir); err != nil {
		return result, err
	}
	lock, err := lockWorkspaceFile(filepath.Join(dir, hex.EncodeToString([]byte{bucket})))
	if err != nil {
		return result, err
	}
	defer lock.Close()
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if _, err := os.Lstat(target); err == nil {
		return result, errors.New("a file already exists at the AC Chat save path")
	} else if !errors.Is(err, os.ErrNotExist) {
		return result, err
	}
	key := hash([]byte(cfg.StateDir + "\x00" + resource + "\x00" + peer + "\x00" + id + "\x00" + target + "\x00" + note.Attachment.SHA256))
	staging := filepath.Join(parent, ".ac-chat-export-"+key)
	if err := privateDir(staging); err != nil {
		return result, err
	}
	body, err := os.OpenFile(filepath.Join(staging, "attachment"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return result, err
	}
	defer body.Close()
	result = ChatFileExport{Path: path, Size: note.Attachment.Size, SHA256: note.Attachment.SHA256}
	checkpoint := filepath.Join(staging, "checkpoint.json")
	source := filepath.Join(chatFileDir(cfg, resource, peer, note.MessageID), "body")
	verified, err := advanceChatExport(ctx, source, body, checkpoint, batchBytes, &result)
	if err != nil || !verified {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if err := os.Link(body.Name(), target); err != nil {
		return result, err
	}
	result.Complete, result.Verified = true, true
	_ = os.RemoveAll(staging)
	return result, nil
}

func advanceChatExport(ctx context.Context, source string, body *os.File, path string, batchBytes int64, result *ChatFileExport) (bool, error) {
	var checkpoint chatExportCheckpoint
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		if strict(raw, &checkpoint) != nil || checkpoint.Offset < 0 || checkpoint.Offset > result.Size ||
			checkpoint.VerifyOffset < 0 || checkpoint.VerifyOffset > checkpoint.Offset ||
			(checkpoint.VerifyOffset > 0 && checkpoint.Offset != result.Size) {
			return false, ErrUnavailable
		}
	case !errors.Is(err, os.ErrNotExist):
		return false, err
	}
	info, err := body.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < checkpoint.Offset {
		return false, ErrUnavailable
	}
	// A stopped helper may have written bytes before advancing the checkpoint.
	if info.Size() > checkpoint.Offset {
		if err := body.Truncate(checkpoint.Offset); err != nil {
			return false, err
		}
	}
	if checkpoint.Offset < result.Size {
		input, err := os.Open(source)
		if err != nil {
			return false, err
		}
		defer input.Close()
		if _, err := body.Seek(checkpoint.Offset, io.SeekStart); err != nil {
			return false, err
		}
		count := min(batchBytes, result.Size-checkpoint.Offset)
		if _, err := io.CopyN(body, io.NewSectionReader(input, checkpoint.Offset, count), count); err != nil {
			return false, err
		}
		if err := body.Sync(); err != nil {
			return false, err
		}
		checkpoint.Offset += count
		batchBytes -= count
	}
	verified := false
	if checkpoint.Offset == result.Size && (batchBytes > 0 || checkpoint.VerifyOffset == result.Size) {
		digest := sha256.New()
		if checkpoint.VerifyOffset > 0 {
			if err := digest.(encoding.BinaryUnmarshaler).UnmarshalBinary(checkpoint.DigestState); err != nil {
				return false, ErrUnavailable
			}
		}
		count := min(batchBytes, result.Size-checkpoint.VerifyOffset)
		if _, err := io.CopyN(digest, io.NewSectionReader(body, checkpoint.VerifyOffset, count), count); err != nil {
			return false, err
		}
		checkpoint.VerifyOffset += count
		if checkpoint.VerifyOffset == result.Size {
			if hex.EncodeToString(digest.Sum(nil)) != result.SHA256 {
				return false, errors.New("the staged AC Chat attachment did not match its SHA-256")
			}
			verified = true
		}
		checkpoint.DigestState, err = digest.(encoding.BinaryMarshaler).MarshalBinary()
		if err != nil {
			return false, err
		}
	}
	if err := save(path, checkpoint); err != nil {
		return false, err
	}
	result.NextOffset, result.VerifiedBytes = checkpoint.Offset, checkpoint.VerifyOffset
	return verified, ctx.Err()
}
