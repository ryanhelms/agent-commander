package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentcommander/internal/harness"
	"agentcommander/internal/localapi"
)

func TestHarnessesCatalogCommandArguments(t *testing.T) {
	for _, args := range [][]string{
		{"catalog", "harnesses-source", "https://catalog.example.test/entry", "https://catalog.example.test/signature"},
		{"catalog", "harnesses-refresh", "unexpected"},
	} {
		if err := catalogCommand.run(t.Context(), commandEnv{}, args); err == nil ||
			!strings.HasPrefix(err.Error(), "usage: agentctl catalog "+args[1]) {
			t.Fatalf("%s with wrong arguments returned %v", args[1], err)
		}
	}
}

func TestHarnessesCatalogCommandPinsSourceUsingABoundedKeyFile(t *testing.T) {
	dir := t.TempDir()
	env := commandEnv{paths: localapi.Paths{State: dir}}
	keyFile := filepath.Join(t.TempDir(), "publisher.pem")
	const entryURL = "https://catalog.example.test/harnesses.json"
	const signatureURL = "https://catalog.example.test/harnesses.sig"
	args := []string{"catalog", "harnesses-source", entryURL, signatureURL, keyFile}

	if err := os.WriteFile(keyFile, make([]byte, (64<<10)+1), 0600); err != nil {
		t.Fatal(err)
	}
	if err := catalogCommand.run(t.Context(), env, args); err == nil ||
		!strings.Contains(err.Error(), "catalog proof file exceeds 64 KiB") {
		t.Fatalf("oversized public key returned %v", err)
	}

	const invalidProof = "synthetic-invalid-proof"
	if err := os.WriteFile(keyFile, []byte(invalidProof), 0600); err != nil {
		t.Fatal(err)
	}
	if err := catalogCommand.run(t.Context(), env, args); err == nil || strings.Contains(err.Error(), invalidProof) {
		t.Fatalf("malformed public key returned an unsafe or missing error: %v", err)
	}

	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	key := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	if err := os.WriteFile(keyFile, key, 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := catalogCommand.run(t.Context(), env, args); err != nil {
			t.Fatalf("configure or reapply source: %v", err)
		}
	}
	args[3] = "https://catalog.example.test/another.sig"
	if err := catalogCommand.run(t.Context(), env, args); err == nil {
		t.Fatal("changed signature endpoint replaced the pinned source")
	}
}

type harnessesCatalogTransport func(*http.Request) (*http.Response, error)

func (f harnessesCatalogTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestHarnessesCatalogRefreshCLIUsesBoundedHTTPSProof(t *testing.T) {
	const origin = "https://publisher.example.test"
	const entryURL = origin + "/entry?access=fixture-query"
	const redirectedURL = "https://cdn.example.test/entry"
	env := commandEnv{paths: localapi.Paths{State: t.TempDir()}}
	refresh := []string{"catalog", "harnesses-refresh"}
	if err := catalogCommand.run(t.Context(), env, refresh); err == nil {
		t.Fatal("refresh succeeded without a configured publisher")
	}
	pub, signingKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(t.TempDir(), "publisher.pem")
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := catalogCommand.run(t.Context(), env, []string{"catalog", "harnesses-source", entryURL, origin + "/signature", keyFile}); err != nil {
		t.Fatal(err)
	}
	manifest := []byte("{\"version\":1,\"revision\":1,\"harnesses\":[]}\n")
	signature := ed25519.Sign(signingKey, manifest)
	transport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = transport })
	var sent []string
	mode := "valid"
	http.DefaultTransport = harnessesCatalogTransport(func(req *http.Request) (*http.Response, error) {
		sent = append(sent, req.URL.String())
		res := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Request: req}
		var raw []byte
		switch req.URL.String() {
		case entryURL:
			raw = manifest
			switch mode {
			case "oversized entry":
				raw = bytes.Repeat([]byte(" "), 257<<10)
			case "cross-origin":
				res.StatusCode = http.StatusFound
				res.Header.Set("Location", redirectedURL)
			case "downgrade":
				res.StatusCode = http.StatusFound
				res.Header.Set("Location", "http://publisher.example.test/entry")
			}
		case redirectedURL:
			if referer := req.Header.Get("Referer"); referer != "" {
				t.Errorf("redirect carried a proof endpoint Referer: %q", referer)
			}
			raw = manifest
		case origin + "/signature":
			raw = signature
			if mode == "oversized signature" {
				raw = append(bytes.Clone(signature), 0)
			}
		default:
			return nil, errors.New("unexpected fixture URL")
		}
		res.Body = io.NopCloser(bytes.NewReader(raw))
		return res, nil
	})
	for _, failure := range []string{"oversized entry", "oversized signature", "downgrade"} {
		mode = failure
		sent = nil
		if err := catalogCommand.run(t.Context(), env, refresh); err == nil {
			t.Fatalf("%s refresh succeeded", failure)
		}
		want := []string{entryURL}
		if failure == "oversized signature" {
			want = append(want, origin+"/signature")
		}
		if !slices.Equal(sent, want) {
			t.Fatalf("%s fetched %v, want %v", failure, sent, want)
		}
	}
	mode = "cross-origin"
	sent = nil
	stdout, err := os.CreateTemp(t.TempDir(), "receipt")
	if err != nil {
		t.Fatal(err)
	}
	defer stdout.Close()
	err = func() error {
		original := os.Stdout
		defer func() { os.Stdout = original }()
		os.Stdout = stdout
		return catalogCommand.run(t.Context(), env, refresh)
	}()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sent, []string{entryURL, redirectedURL, origin + "/signature"}) {
		t.Fatalf("refresh requested unexpected endpoints: %v", sent)
	}
	if _, err := stdout.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	var receipt harness.SignedCatalogReceipt
	want := fmt.Sprintf("%x", sha256.Sum256(manifest))
	if err := json.NewDecoder(stdout).Decode(&receipt); err != nil || receipt.Revision != 1 ||
		receipt.CatalogSHA256 != want || len(receipt.PublisherKeySHA256) != 64 {
		t.Fatalf("unexpected refresh receipt %+v: %v", receipt, err)
	}
}
