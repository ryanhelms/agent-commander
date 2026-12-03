package device

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"

	"agentcommander.network/pilot/internal/identity"
)

func TestPolicyStageRecordPreservesBytesAndBindsIdentity(t *testing.T) {
	binding := policyStageBinding{Version: 1, InstanceID: "instance", Relay: "https://relay.example", User: "user", Device: "device"}
	for _, raw := range [][]byte{[]byte(" \n null \t"), []byte("{\n \"Grants\": [], \"future\": {\"text\":\"é\"}\n}\n")} {
		name, staged, err := policyStageRecord(binding, raw, policyStageCheckpoint{})
		if err != nil {
			t.Fatal(err)
		}
		headerSize := int(binary.BigEndian.Uint32(staged))
		if !bytes.Equal(staged[13+headerSize:], raw) {
			t.Fatal("staging changed policy bytes")
		}
		var got policyStageBinding
		if err := json.Unmarshal(staged[4:4+headerSize], &got); err != nil || got != binding {
			t.Fatal("staging lost identity binding")
		}
		for _, changed := range []policyStageBinding{
			{Version: 1, InstanceID: "other", Relay: binding.Relay, User: binding.User, Device: binding.Device},
			{Version: 1, InstanceID: binding.InstanceID, Relay: "https://other.example", User: binding.User, Device: binding.Device},
			{Version: 1, InstanceID: binding.InstanceID, Relay: binding.Relay, ServerID: "other-server", User: binding.User, Device: binding.Device},
			{Version: 1, InstanceID: binding.InstanceID, Relay: binding.Relay, Pin: "other-pin", User: binding.User, Device: binding.Device},
			{Version: 1, InstanceID: binding.InstanceID, Relay: binding.Relay, User: "other", Device: binding.Device},
			{Version: 1, InstanceID: binding.InstanceID, Relay: binding.Relay, User: binding.User, Device: "other"},
		} {
			other, _, err := policyStageRecord(changed, raw, policyStageCheckpoint{})
			if err != nil || other == name {
				t.Fatal("distinct identity selected the same staged record")
			}
		}
	}
}

func TestPolicyStageRecordRejectsAmbiguityAndOversize(t *testing.T) {
	binding := policyStageBinding{Version: 1, InstanceID: "instance", Relay: "https://relay.example", User: "user", Device: "device"}
	for _, raw := range [][]byte{
		nil, []byte(`[]`), []byte(`{"Grants":[],"grants":[]}`),
		[]byte(`{"future":{"x":1,"\u0078":2}}`), []byte(`{"future":"\ud800"}`),
		[]byte("{\"future\":\"\xff\"}"), []byte(`{"future":` + strings.Repeat("1", 129) + `}`),
		[]byte(`{"future":"` + strings.Repeat("x", 64<<10) + `"}`),
		append([]byte("null"), bytes.Repeat([]byte(" "), policyStageLimit)...),
	} {
		if _, _, err := policyStageRecord(binding, raw, policyStageCheckpoint{}); err == nil {
			t.Fatal("accepted ambiguous or oversized policy")
		}
	}
	// A valid policy at the object limit can still exceed the store limit once
	// the identity binding and its framing are included.
	raw := append([]byte("null"), bytes.Repeat([]byte(" "), policyStageLimit-4)...)
	if _, _, err := policyStageRecord(binding, raw, policyStageCheckpoint{}); err == nil {
		t.Fatal("accepted a record exceeding the store limit after framing")
	}
}

func TestPolicyStageRecordAtProtectedSizeLimit(t *testing.T) {
	binding := policyStageBinding{Version: 1, InstanceID: "instance", Relay: "https://relay.example", User: "user", Device: "device"}
	header, err := json.Marshal(binding)
	if err != nil {
		t.Fatal(err)
	}
	raw := append([]byte("null"), bytes.Repeat([]byte(" "), policyStageLimit-13-len(header)-4)...)
	_, record, err := policyStageRecord(binding, raw, policyStageCheckpoint{})
	if err != nil || len(record) != policyStageLimit {
		t.Fatalf("protected-size boundary: size %d, error %v", len(record), err)
	}
	raw = append(raw, ' ')
	if _, _, err := policyStageRecord(binding, raw, policyStageCheckpoint{}); err == nil {
		t.Fatal("accepted a framed record over the protected-size limit")
	}
}

func TestPolicyStageBindingRejectsMalformedAndOversizedFields(t *testing.T) {
	base := policyStageBinding{Version: 1, InstanceID: "instance", Relay: "https://relay.example", User: "user", Device: "device"}
	mutations := []func(*policyStageBinding, string){
		func(b *policyStageBinding, v string) { b.InstanceID = v },
		func(b *policyStageBinding, v string) { b.Relay = v },
		func(b *policyStageBinding, v string) { b.ServerID = v },
		func(b *policyStageBinding, v string) { b.Pin = v },
		func(b *policyStageBinding, v string) { b.User = v },
		func(b *policyStageBinding, v string) { b.Device = v },
	}
	for _, mutate := range mutations {
		for _, malformed := range []string{string([]byte{0xff}), string([]byte{0xfe}), "value\x00other", strings.Repeat("x", 2049)} {
			candidate := base
			mutate(&candidate, malformed)
			if _, _, err := policyStageRecord(candidate, []byte(`{}`), policyStageCheckpoint{}); err == nil {
				t.Fatal("accepted malformed or oversized identity")
			}
		}
		valid := base
		mutate(&valid, "\ufffd")
		if _, _, err := policyStageRecord(valid, []byte(`{}`), policyStageCheckpoint{}); err != nil {
			t.Fatal("rejected a valid replacement character")
		}
	}
}

func TestPolicyStageCheckpointFramesAndValidation(t *testing.T) {
	binding := policyStageBinding{Version: 1, InstanceID: "instance", Relay: "https://relay.example", User: "owner", Device: "device"}
	policy := []byte(" {\"Grants\":[]} \n")
	valid, err := json.Marshal(managedChat{PairingID: strings.Repeat("a", 32), Device: binding.Device, Resource: ownerChatResource(identity.Session{User: binding.User, Device: binding.Device}), Peer: "other", Handle: "my-handle", PeerHandle: "peer-handle"})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	var records [][]byte
	for _, checkpoint := range []policyStageCheckpoint{{}, {exists: true, raw: []byte(" \nnull\t")}, {exists: true, raw: append(valid, '\n')}} {
		name, record, err := policyStageRecord(binding, policy, checkpoint)
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
		records = append(records, record)
		header := int(binary.BigEndian.Uint32(record))
		pos := 4 + header
		if string(record[pos:pos+4]) != "ACD2" {
			t.Fatal("missing combined-stage version marker")
		}
		pos += 4
		policyLen := int(binary.BigEndian.Uint32(record[pos:]))
		present := record[pos+4] == 1
		pos += 5
		if policyLen != len(policy) || !bytes.Equal(record[pos:pos+policyLen], policy) || present != checkpoint.exists || !bytes.Equal(record[pos+policyLen:], checkpoint.raw) {
			t.Fatal("stage changed source bytes or presence")
		}
	}
	if names[0] != names[1] || names[1] != names[2] || bytes.Equal(records[0], records[1]) || bytes.Equal(records[1], records[2]) {
		t.Fatal("checkpoint states were not distinguished in the same identity slot")
	}
	for _, raw := range [][]byte{nil, []byte(`[]`), []byte(`{}`), []byte(`{"peer":"x","Peer":"y"}`), []byte(`{"x":"\ud800"}`), []byte("{\"x\":\"\xff\"}"), []byte(`{"x":"` + strings.Repeat("x", 64<<10) + `"}`)} {
		if _, _, err := policyStageRecord(binding, policy, policyStageCheckpoint{exists: true, raw: raw}); err == nil {
			t.Fatal("accepted invalid or ambiguous checkpoint")
		}
	}
	if _, _, err := policyStageRecord(binding, policy, policyStageCheckpoint{raw: []byte("null")}); err == nil {
		t.Fatal("accepted bytes for absent checkpoint")
	}
}

func TestCombinedPolicyAndCheckpointMustFitRecordLimit(t *testing.T) {
	binding := policyStageBinding{Version: 1, InstanceID: "instance", Relay: "https://relay.example", User: "owner", Device: "device"}
	policy := append([]byte("null"), bytes.Repeat([]byte(" "), policyStageLimit/2)...)
	checkpoint := append([]byte("null"), bytes.Repeat([]byte(" "), policyStageLimit/2)...)
	if _, _, err := policyStageRecord(binding, policy, policyStageCheckpoint{exists: true, raw: checkpoint}); err == nil {
		t.Fatal("accepted a combined snapshot exceeding the store limit")
	}
}
