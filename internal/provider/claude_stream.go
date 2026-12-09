package provider

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

type claudeTextScope struct{ session, parent string }

type claudePartialBlock struct {
	claudeTextScope
	message   string // Claude's message ID, when the stream reported one
	key       string // display address shared by every update for this block
	index     int
	text      string
	truncated bool
	streamed  string // text last published as a structured update
	printed   bool   // printed at a boundary; a late envelope may still correct it
}

type claudeMessage struct {
	claudeTextScope
	id, key string
}

// claudeText is one assistant text block ready for the terminal and console.
// An empty key is an ordinary unaddressed text event.
type claudeText struct {
	text, key, streamed string
	printed             bool
}

type claudeBlock struct {
	contentBlock
	claudeText
}

// The CLI sends partial blocks and complete assistant envelopes for the same
// message. Partial text is published as structured updates under a stable
// address. The envelope then supplies the exact text for the same address.
// Unmatched blocks are printed at the next message, tool result, turn result
// or stream end.
type claudePartialText struct {
	blocks   []claudePartialBlock
	messages []claudeMessage
}

func (p *claudePartialText) observe(frame streamEvent, emit func(claudeText), stream func(claudeText)) {
	var event struct {
		Type         string
		Index        int
		Message      struct{ ID string }
		Delta        struct{ Type, Text string }
		ContentBlock struct{ Type, Text string } `json:"content_block"`
	}
	if json.Unmarshal(frame.Event, &event) != nil {
		return
	}
	scope := claudeTextScope{frame.Session, frame.Parent}
	var text string
	switch event.Type {
	case "message_start":
		p.finish(scope, emit)
		p.start(scope, event.Message.ID)
		return
	case "message_stop":
		p.flush(scope, emit)
		return
	case "content_block_start":
		if event.ContentBlock.Type == "text" {
			text = event.ContentBlock.Text
		}
	case "content_block_delta":
		if event.Delta.Type == "text_delta" {
			text = event.Delta.Text
		}
	}
	if text == "" {
		return
	}
	block := p.block(scope, event.Index, emit)
	block.printed = false
	block.append(text)
	if block.text != block.streamed {
		// streamed carries the previous update, so the first one can publish at once.
		previous := block.streamed
		block.streamed = block.text
		stream(claudeText{text: block.text, key: block.key, streamed: previous})
	}
}

func (p *claudePartialText) start(scope claudeTextScope, id string) {
	p.messages = deleteScope(p.messages, scope)
	const maxScopes = 64
	if len(p.messages) == maxScopes {
		p.messages = p.messages[1:]
	}
	p.messages = append(p.messages, claudeMessage{scope, id, newSessionID()})
}

func deleteScope(messages []claudeMessage, scope claudeTextScope) []claudeMessage {
	kept := messages[:0]
	for _, m := range messages {
		if m.claudeTextScope != scope {
			kept = append(kept, m)
		}
	}
	return kept
}

func (p *claudePartialText) message(scope claudeTextScope) claudeMessage {
	for _, m := range p.messages {
		if m.claudeTextScope == scope {
			return m
		}
	}
	p.start(scope, "")
	return p.messages[len(p.messages)-1]
}

func (p *claudePartialText) block(scope claudeTextScope, index int, emit func(claudeText)) *claudePartialBlock {
	for i := range p.blocks {
		if p.blocks[i].claudeTextScope == scope && p.blocks[i].index == index {
			return &p.blocks[i]
		}
	}
	const maxPartialBlocks = 16
	if len(p.blocks) == maxPartialBlocks {
		p.blocks[0].emit(emit)
		p.blocks = p.blocks[1:]
	}
	m := p.message(scope)
	p.blocks = append(p.blocks, claudePartialBlock{claudeTextScope: scope, message: m.id,
		key: "claude-text:" + m.key + ":" + strconv.Itoa(index), index: index})
	return &p.blocks[len(p.blocks)-1]
}

func (b *claudePartialBlock) append(text string) {
	if b.truncated {
		return
	}
	room := maxConsoleEventBytes - len(b.text)
	if len(text) > room {
		for room > 0 && !utf8.RuneStart(text[room]) {
			room--
		}
		text = text[:room]
		b.truncated = true
	}
	b.text += text
}

// emit prints a block that no envelope completed. Its structured row already
// shows the same text.
func (b *claudePartialBlock) emit(emit func(claudeText)) {
	if b.printed {
		return
	}
	b.printed = true
	emit(claudeText{text: b.text, key: b.key, streamed: b.streamed})
	if b.truncated {
		emit(claudeText{text: "[Claude partial text exceeded the console preview limit]"})
	}
}

// merge binds each complete text block to the earliest pending block of the
// same session, parent and message. The envelope's text replaces the partial
// text, so a correction updates the same row. Blocks that do not belong to
// this envelope stay pending.
func (p *claudePartialText) merge(frame streamEvent, blocks []contentBlock) []claudeBlock {
	var message struct{ ID string }
	_ = json.Unmarshal(frame.Message, &message)
	scope := claudeTextScope{frame.Session, frame.Parent}
	merged := make([]claudeBlock, 0, len(blocks))
	for _, b := range blocks {
		item := claudeBlock{contentBlock: b, claudeText: claudeText{text: b.Text}}
		if b.Type == "text" {
			match := -1
			for i, partial := range p.blocks {
				if partial.claudeTextScope == scope && (message.ID == "" || partial.message == "" || partial.message == message.ID) &&
					(match < 0 || partial.index < p.blocks[match].index) {
					match = i
				}
			}
			if match >= 0 {
				partial := p.blocks[match]
				item.key, item.streamed, item.printed = partial.key, partial.streamed, partial.printed
				p.blocks = append(p.blocks[:match], p.blocks[match+1:]...)
			}
		}
		merged = append(merged, item)
	}
	return merged
}

// discardMessage returns addresses for an empty API error's exact message.
// Its partial text must neither remain visible nor print at a later boundary.
func (p *claudePartialText) discardMessage(frame streamEvent) []string {
	var message struct{ ID string }
	if json.Unmarshal(frame.Message, &message) != nil || message.ID == "" {
		return nil
	}
	scope := claudeTextScope{frame.Session, frame.Parent}
	var addresses []string
	p.blocks = slices.DeleteFunc(p.blocks, func(block claudePartialBlock) bool {
		if block.claudeTextScope != scope || block.message != message.ID {
			return false
		}
		addresses = append(addresses, block.key)
		return true
	})
	return addresses
}

// flush prints pending blocks at a message boundary but keeps their
// addresses until the scope's next message, so a late envelope can correct
// them without printing the same text again.
func (p *claudePartialText) flush(scope claudeTextScope, emit func(claudeText)) {
	for i := range p.blocks {
		if p.blocks[i].claudeTextScope == scope {
			p.blocks[i].emit(emit)
		}
	}
}

func (p *claudePartialText) finish(scope claudeTextScope, emit func(claudeText)) {
	p.flush(scope, emit)
	kept := p.blocks[:0]
	for _, b := range p.blocks {
		if b.claudeTextScope != scope {
			kept = append(kept, b)
		}
	}
	p.blocks = kept
}

func (p *claudePartialText) finishAll(emit func(claudeText)) {
	for i := range p.blocks {
		p.blocks[i].emit(emit)
	}
	p.blocks, p.messages = nil, nil
}

// repeatsShownText reports whether a turn result only restates assistant text
// that was already shown for the final message.
func repeatsShownText(result string, shown []string) bool {
	result = strings.TrimSpace(result)
	if result == "" || len(shown) == 0 {
		return result == ""
	}
	for _, sep := range []string{"\n\n", "\n", ""} {
		if strings.TrimSpace(strings.Join(shown, sep)) == result {
			return true
		}
	}
	return strings.TrimSpace(shown[len(shown)-1]) == result
}
