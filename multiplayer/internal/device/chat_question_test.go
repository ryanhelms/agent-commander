package device

import (
	"path/filepath"
	"testing"
	"time"

	"agentcommander.network/pilot/internal/identity"
)

func TestVerifyFileQuestionReceipt(t *testing.T) {
	agent := &Agent{cfg: Config{Dir: t.TempDir()}}
	session := identity.Session{User: "sender", Device: "sender-device"}
	const peer = "paired-recipient"
	const question = "Which dock is listed?"
	id := key("message")
	path := filepath.Join(agent.chatSentDir(session, peer), "items", id+".json")
	if err := privateDir(filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
	if agent.verifyFileQuestionReceipt(session, peer, id, key(question)) ||
		!agent.verifyFileQuestionReceipt(session, peer, id, "") {
		t.Fatal("a question receipt without matching local intent was accepted or legacy evidence was refused")
	}
	record := chatSentRecord{chatSentContent: chatSentContent{MessageID: id, Question: question}, AttemptedAt: time.Now()}
	if err := save(path, record); err != nil {
		t.Fatal(err)
	}
	if !agent.verifyFileQuestionReceipt(session, peer, id, key(question)) ||
		agent.verifyFileQuestionReceipt(session, peer, id, key(question+" changed")) ||
		agent.verifyFileQuestionReceipt(session, peer, id, "") ||
		agent.verifyFileQuestionReceipt(session, "different-recipient", id, key(question)) {
		t.Fatal("the receipt did not require the original question and recipient")
	}
}
