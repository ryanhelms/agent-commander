package actions

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const chatHistoryTimestamp = "20060102T150405.000000000Z"
const chatHistoryPageLimit = 32

type ChatHistoryResult struct {
	Messages   []ChatNote `json:"messages"`
	NextBefore string     `json:"nextBefore,omitempty"`
	Incomplete bool       `json:"incomplete"`
}

// ChatHistoryVersionFiles returns the live mailbox and its history completeness
// marker. Archiving happens before a successful live mailbox commit.
func ChatHistoryVersionFiles(cfg Config, resource string) [2]string {
	path := chatPath(cfg, resource)
	return [2]string{path, filepath.Join(chatHistoryDir(path), "incomplete.json")}
}

func chatHistoryDir(path string) string {
	return filepath.Join(filepath.Dir(path), "history")
}

func chatPeerHistoryDir(path, peer string) string {
	return filepath.Join(chatHistoryDir(path), hash([]byte(peer)))
}

func chatHistoryKey(note coordinatorNote) string {
	return note.ReceivedAt.UTC().Format(chatHistoryTimestamp) + "-" + note.ID
}

// Save the note and its chronological index before removing it from the live
// inbox. A crash leaves the old note in the live inbox, where it takes
// precedence over its archived copy. Both writes are safe to repeat.
func archiveChatNote(path string, note coordinatorNote, wasTruncated bool) error {
	dir := chatPeerHistoryDir(path, note.Peer)
	items, index := filepath.Join(dir, "items"), filepath.Join(dir, "index")
	for _, path := range []string{items, index} {
		if err := privateDir(path); err != nil {
			return ErrUnavailable
		}
	}
	coverage := filepath.Join(chatHistoryDir(path), "incomplete.json")
	if _, err := os.Stat(coverage); errors.Is(err, os.ErrNotExist) {
		if err := save(coverage, wasTruncated); err != nil {
			return ErrUncertain
		}
	} else if err != nil {
		return ErrUnavailable
	}
	if err := save(filepath.Join(items, note.ID+".json"), note); err != nil {
		return ErrUncertain
	}
	if err := save(filepath.Join(index, chatHistoryKey(note)+".json"), true); err != nil {
		return ErrUncertain
	}
	return nil
}

func archivedChatNote(path, peer, id string) (coordinatorNote, bool, error) {
	var note coordinatorNote
	if !identifier.MatchString(id) {
		return note, false, ErrInvalid
	}
	body, err := os.ReadFile(filepath.Join(chatPeerHistoryDir(path, peer), "items", id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return note, false, nil
	}
	if err != nil || strict(body, &note) != nil || note.Peer != peer || note.ID != id {
		return note, false, ErrUnavailable
	}
	return note, true, nil
}

func findChatMailboxNote(path, peer, id string, live []coordinatorNote) (coordinatorNote, error) {
	for _, note := range live {
		if note.Peer == peer && note.ID == id {
			return note, nil
		}
	}
	note, found, err := archivedChatNote(path, peer, id)
	if err != nil {
		return note, err
	}
	if !found {
		return note, ErrDenied
	}
	return note, nil
}

// Look up an explicit correlation in the existing archive, newest first.
// Archive records are written before eviction and are immutable thereafter.
func archivedChatReply(ctx context.Context, path, peer, replyTo string) (coordinatorNote, bool, error) {
	entries, err := os.ReadDir(filepath.Join(chatPeerHistoryDir(path, peer), "index"))
	if errors.Is(err, os.ErrNotExist) {
		return coordinatorNote{}, false, nil
	}
	if err != nil {
		return coordinatorNote{}, false, ErrUnavailable
	}
	const idOffset = len(chatHistoryTimestamp) + 1
	for i := len(entries) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return coordinatorNote{}, false, err
		}
		key, ok := strings.CutSuffix(entries[i].Name(), ".json")
		if !ok || len(key) <= idOffset {
			continue
		}
		note, found, err := archivedChatNote(path, peer, key[idOffset:])
		if err != nil || !found || chatHistoryKey(note) != key {
			return coordinatorNote{}, false, ErrUnavailable
		}
		if note.ReplyTo == replyTo {
			return note, true, nil
		}
	}
	return coordinatorNote{}, false, nil
}

// Resume a forward read from a retained cursor. The live snapshot wins over
// any overlapping archive copies left by eviction or an interrupted commit.
func resumeChatInbox(ctx context.Context, path, peer, after string, live coordinatorMailbox) (coordinatorMailbox, error) {
	for i, note := range live.Messages {
		if note.ID == after {
			return coordinatorMailbox{Messages: live.Messages[i+1:]}, nil
		}
	}
	cursor, found, err := archivedChatNote(path, peer, after)
	if err != nil {
		return coordinatorMailbox{}, err
	}
	if !found {
		return live.after(after), nil
	}
	return continueChatInbox(ctx, path, peer, chatHistoryKey(cursor), live)
}

func continueChatInbox(ctx context.Context, path, peer, cutoff string, live coordinatorMailbox) (coordinatorMailbox, error) {
	entries, err := os.ReadDir(filepath.Join(chatPeerHistoryDir(path, peer), "index"))
	if errors.Is(err, os.ErrNotExist) {
		return live, nil
	}
	if err != nil {
		return coordinatorMailbox{}, ErrUnavailable
	}
	liveIDs := make(map[string]bool, len(live.Messages))
	for _, note := range live.Messages {
		liveIDs[note.ID] = true
	}
	const idOffset = len(chatHistoryTimestamp) + 1
	notes := make([]coordinatorNote, 0, chatHistoryPageLimit)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return coordinatorMailbox{}, err
		}
		key, valid := strings.CutSuffix(entry.Name(), ".json")
		if !valid || key <= cutoff || len(key) <= idOffset || liveIDs[key[idOffset:]] {
			continue
		}
		note, found, err := archivedChatNote(path, peer, key[idOffset:])
		if err != nil || !found || chatHistoryKey(note) != key {
			return coordinatorMailbox{}, ErrUnavailable
		}
		notes = append(notes, note)
		if len(notes) == chatHistoryPageLimit {
			break
		}
	}
	notes = append(notes, live.Messages[:min(len(live.Messages), chatHistoryPageLimit-len(notes))]...)
	return coordinatorMailbox{Messages: notes}, nil
}

// The archive is written before the live snapshot changes. Looking in the
// live inbox first and the archive second cannot miss a note during eviction.
func FindChatNote(ctx context.Context, cfg Config, resource, peer, id string) (ChatNote, error) {
	if err := ctx.Err(); err != nil {
		return ChatNote{}, err
	}
	path := chatPath(cfg, resource)
	live, err := readMailbox(path)
	if err != nil {
		return ChatNote{}, err
	}
	note, err := findChatMailboxNote(path, peer, id, live.Messages)
	if err != nil {
		return ChatNote{}, err
	}
	return chatNoteView(cfg, note, false), nil
}

func ChatHistory(ctx context.Context, cfg Config, resource, peer, before string, limit int) (ChatHistoryResult, error) {
	result := ChatHistoryResult{Messages: make([]ChatNote, 0)}
	if limit < 1 || limit > chatHistoryPageLimit || (before != "" && !identifier.MatchString(before)) {
		return result, ErrInvalid
	}
	path := chatPath(cfg, resource)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if before != "" {
			return result, ErrDenied
		}
		return result, nil
	} else if err != nil {
		return result, ErrUnavailable
	}
	lock, err := lockWorkspaceFile(filepath.Join(filepath.Dir(path), ".lock"))
	if err != nil {
		return result, ErrUnavailable
	}
	defer lock.Close()
	if err := ctx.Err(); err != nil {
		return result, err
	}
	live, err := readMailbox(path)
	if err != nil {
		return result, err
	}
	result.Incomplete = live.Truncated
	if raw, err := os.ReadFile(filepath.Join(chatHistoryDir(path), "incomplete.json")); err == nil {
		if strict(raw, &result.Incomplete) != nil {
			return result, ErrUnavailable
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return result, ErrUnavailable
	}
	var cutoff string
	if before != "" {
		note, err := findChatMailboxNote(path, peer, before, live.Messages)
		if err != nil {
			return result, err
		}
		cutoff = chatHistoryKey(note)
	}
	entries, err := os.ReadDir(filepath.Join(chatPeerHistoryDir(path, peer), "index"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return result, ErrUnavailable
	}
	liveByID := make(map[string]coordinatorNote, len(live.Messages))
	var keys []string
	for _, note := range live.Messages {
		if note.Peer != peer {
			continue
		}
		liveByID[note.ID] = note
		if key := chatHistoryKey(note); cutoff == "" || key < cutoff {
			keys = append(keys, key)
		}
	}
	const idOffset = len(chatHistoryTimestamp) + 1
	for i := len(entries) - 1; i >= 0; i-- {
		name := entries[i].Name()
		key, ok := strings.CutSuffix(name, ".json")
		if !ok || len(key) <= idOffset || (cutoff != "" && key >= cutoff) {
			continue
		}
		if _, live := liveByID[key[idOffset:]]; live {
			continue
		}
		keys = append(keys, key)
		if len(keys) >= limit+len(liveByID)+1 {
			break
		}
	}
	slices.Sort(keys)
	slices.Reverse(keys)
	for _, key := range keys[:min(limit, len(keys))] {
		id := key[idOffset:]
		note, ok := liveByID[id]
		if !ok {
			var err error
			note, ok, err = archivedChatNote(path, peer, id)
			if err != nil || !ok || chatHistoryKey(note) != key {
				return result, ErrUnavailable
			}
		}
		result.Messages = append(result.Messages, chatNoteView(cfg, note, true))
	}
	if len(keys) > limit {
		result.NextBefore = result.Messages[len(result.Messages)-1].ID
	}
	return result, nil
}

// ChatHistoryPeers lists the peer identities in one owner mailbox. Older
// archives use hashed peer directories, so read one archived note per folder
// to recover the identity without loading the retained message bodies.
func ChatHistoryPeers(ctx context.Context, cfg Config, resource string) ([]string, error) {
	path := chatPath(cfg, resource)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	} else if err != nil {
		return nil, ErrUnavailable
	}
	lock, err := lockWorkspaceFile(filepath.Join(filepath.Dir(path), ".lock"))
	if err != nil {
		return nil, ErrUnavailable
	}
	defer lock.Close()

	live, err := readMailbox(path)
	if err != nil {
		return nil, err
	}
	peers := make(map[string]string)
	for _, note := range live.Messages {
		if note.Peer != "" {
			peers[hash([]byte(note.Peer))] = note.Peer
		}
	}
	history := chatHistoryDir(path)
	folders, err := os.ReadDir(history)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, ErrUnavailable
	}
	for _, folder := range folders {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !folder.IsDir() || peers[folder.Name()] != "" {
			continue
		}
		items := filepath.Join(history, folder.Name(), "items")
		entries, err := os.ReadDir(items)
		if err != nil {
			return nil, ErrUnavailable
		}
		for _, entry := range entries {
			id, ok := strings.CutSuffix(entry.Name(), ".json")
			if !ok || entry.IsDir() || !identifier.MatchString(id) {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(items, entry.Name()))
			var note coordinatorNote
			if err != nil || strict(raw, &note) != nil || note.ID != id || note.Resource != resource ||
				note.Peer == "" || hash([]byte(note.Peer)) != folder.Name() {
				return nil, ErrUnavailable
			}
			peers[folder.Name()] = note.Peer
			break
		}
	}
	out := make([]string, 0, len(peers))
	for _, peer := range peers {
		out = append(out, peer)
	}
	slices.Sort(out)
	return out, nil
}
