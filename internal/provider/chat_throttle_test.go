package provider

import "testing"

func TestCodexThrottleDiagnostic(t *testing.T) {
	const start = "WARN codex_core::responses_retry: upstream returned "
	const finish = "429 Too Many Requests\n"
	var diagnostic codexThrottleDiagnostic
	_, _ = diagnostic.Write([]byte(start))
	if diagnostic.throttled {
		t.Fatal("provider prefix alone was classified as rate limiting")
	}
	_, _ = diagnostic.Write([]byte(finish))
	if !diagnostic.throttled {
		t.Fatal("rate limit split across writes was not classified")
	}
	for _, line := range []string{
		"external diagnostic 429 Too Many Requests\n",
		"WARN codex_core::responses_retry: 503 Service Unavailable\n",
		"turn completed\n",
	} {
		var unrelated codexThrottleDiagnostic
		_, _ = unrelated.Write([]byte(line))
		if unrelated.throttled {
			t.Fatalf("misclassified provider output %q", line)
		}
	}
}
