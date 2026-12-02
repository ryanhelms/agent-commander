package argumentdigest

import (
	"strconv"
	"strings"
	"testing"
)

func TestValidateObjectMembersV1RejectsAmbiguity(t *testing.T) {
	invalid := []string{
		`{"a":1,"a":2}`,
		`{"K":1,"\u212a":2}`,
		`{"a":{"key":1,"KEY":2}}`,
		`{"\ud800":1}`,
		`{"a":"\ud800"}`,
		`{"a":` + strings.Repeat("9", MaxNumber+1) + `}`,
		`{"a":1} {}`,
		`[]`,
		"{\"\xff\":1}",
	}
	for _, input := range invalid {
		if err := ValidateObjectMembersV1([]byte(input)); err == nil {
			t.Fatal("accepted invalid or ambiguous object")
		}
	}
	for _, input := range []string{`{}`, `{"a":"\ud83d\ude00","b":{"x":1}}`, `{"a":1e999}`} {
		if err := ValidateObjectMembersV1([]byte(input)); err != nil {
			t.Fatalf("rejected valid object: %v", err)
		}
	}
}

func TestValidateObjectMembersV1SizeBoundaries(t *testing.T) {
	const prefix, suffix = `{"a":"`, `"}`
	member := []byte(prefix + strings.Repeat("x", MaxInput-len(prefix)-len(suffix)) + suffix)
	if len(member) != MaxInput {
		t.Fatal("fixture size")
	}
	if err := ValidateObjectMembersV1(member); err != nil {
		t.Fatalf("member at limit: %v", err)
	}
	tooLarge := []byte(prefix + strings.Repeat("x", MaxInput-len(prefix)-len(suffix)+1) + suffix)
	if err := ValidateObjectMembersV1(tooLarge); err == nil {
		t.Fatal("accepted oversized member")
	}
	object := []byte("{}" + strings.Repeat(" ", ObjectMemberMaxInput-2))
	if err := ValidateObjectMembersV1(object); err != nil {
		t.Fatalf("object at limit: %v", err)
	}
	object = append(object, ' ')
	if err := ValidateObjectMembersV1(object); err == nil {
		t.Fatal("accepted oversized object")
	}
}

func TestValidateObjectMembersV1CountBoundaries(t *testing.T) {
	var body strings.Builder
	body.WriteByte('{')
	for i := 0; i < ObjectMemberMaxCount; i++ {
		if i > 0 {
			body.WriteByte(',')
		}
		body.WriteByte('"')
		body.WriteString(strconv.Itoa(i))
		body.WriteString(`":0`)
	}
	body.WriteByte('}')
	if err := ValidateObjectMembersV1([]byte(body.String())); err != nil {
		t.Fatalf("member count at limit: %v", err)
	}
	tooMany := body.String()[:body.Len()-1] + `,"overflow":0}`
	if err := ValidateObjectMembersV1([]byte(tooMany)); err == nil {
		t.Fatal("accepted too many members")
	}
}

func TestValidateObjectMembersV1DetectsFoldAliasAcrossLargeObject(t *testing.T) {
	var body strings.Builder
	body.WriteString(`{"K":0`)
	for i := 0; i < 9000; i++ {
		body.WriteString(`,"value-`)
		body.WriteString(strconv.Itoa(i))
		body.WriteString(`":0`)
	}
	if body.Len() <= MaxInput {
		t.Fatal("fixture is not larger than canonical input")
	}
	if err := ValidateObjectMembersV1([]byte(body.String() + `,"\u212a":0}`)); err == nil {
		t.Fatal("accepted case-fold alias across a large object")
	}
	if err := ValidateObjectMembersV1([]byte(body.String() + `,"Z":0}`)); err != nil {
		t.Fatalf("rejected distinct large-object member: %v", err)
	}
}
