package device

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"
)

func TestPolicyStageRecordPreservesBytesAndBindsIdentity(t *testing.T) {
	binding := policyStageBinding{Version: 1, InstanceID: "instance", Relay: "https://relay.example", User: "user", Device: "device"}
	for _, raw := range [][]byte{[]byte(" \n null \t"), []byte("{\n \"Grants\": [], \"future\": {\"text\":\"é\"}\n}\n")} {
		name, staged, err := policyStageRecord(binding, raw)
		if err != nil {
			t.Fatal(err)
		}
		headerSize := int(binary.BigEndian.Uint32(staged))
		if !bytes.Equal(staged[4+headerSize:], raw) {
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
			other, _, err := policyStageRecord(changed, raw)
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
		if _, _, err := policyStageRecord(binding, raw); err == nil {
			t.Fatal("accepted ambiguous or oversized policy")
		}
	}
	// A valid policy at the object limit can still exceed the store limit once
	// the identity binding and its framing are included.
	raw := append([]byte("null"), bytes.Repeat([]byte(" "), policyStageLimit-4)...)
	if _, _, err := policyStageRecord(binding, raw); err == nil {
		t.Fatal("accepted a record exceeding the store limit after framing")
	}
}

func TestPolicyStageRecordAtProtectedSizeLimit(t *testing.T) {
	binding := policyStageBinding{Version: 1, InstanceID: "instance", Relay: "https://relay.example", User: "user", Device: "device"}
	header, err := json.Marshal(binding)
	if err != nil {
		t.Fatal(err)
	}
	raw := append([]byte("null"), bytes.Repeat([]byte(" "), policyStageLimit-4-len(header)-4)...)
	_, record, err := policyStageRecord(binding, raw)
	if err != nil || len(record) != policyStageLimit {
		t.Fatalf("protected-size boundary: size %d, error %v", len(record), err)
	}
	raw = append(raw, ' ')
	if _, _, err := policyStageRecord(binding, raw); err == nil {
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
			if _, _, err := policyStageRecord(candidate, []byte(`{}`)); err == nil {
				t.Fatal("accepted malformed or oversized identity")
			}
		}
		valid := base
		mutate(&valid, "\ufffd")
		if _, _, err := policyStageRecord(valid, []byte(`{}`)); err != nil {
			t.Fatal("rejected a valid replacement character")
		}
	}
}
