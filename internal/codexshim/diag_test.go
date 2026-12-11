package codexshim

import (
	"strings"
	"testing"
)

// TestRedactDiagnosticLine covers every credential shape the shim can observe
// in its diagnostic mirror: secret JSON fields, bearer header values, complete
// JWTs and a JWT the 500-character preview truncated mid-token. Ordinary
// diagnostic content must survive unchanged.
func TestRedactDiagnosticLine(t *testing.T) {
	jwt := "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ1c2VyLTEyMyJ9.4x_CD-signature-part"
	for _, test := range []struct {
		name string
		in   string
		want []string
	}{
		{
			name: "authToken JSON field",
			in:   `tap stdout +512: {"authToken":"` + jwt + `","expiresAt":1}`,
			want: []string{`"authToken":"[redacted]"`},
		},
		{
			name: "every secret field name",
			in:   `{"accessToken":"a","refreshToken":"b","idToken":"c","token":"d","apiKey":"e","api_key":"f","Authorization":"g","ws-token-file":"C:\\t"}`,
			want: []string{`"accessToken":"[redacted]"`, `"refreshToken":"[redacted]"`, `"idToken":"[redacted]"`,
				`"token":"[redacted]"`, `"apiKey":"[redacted]"`, `"api_key":"[redacted]"`, `"Authorization":"[redacted]"`,
				`"ws-token-file":"C:\\t"`},
		},
		{
			name: "bearer header value",
			in:   `tap stdin +64: Authorization: Bearer abcdefghijklmnop.rest-of-token`,
			want: []string{`Bearer [redacted]`},
		},
		{
			name: "bare JWT without field context",
			in:   `getAuthStatus mirror: ` + jwt,
			want: []string{`[redacted-jwt]`},
		},
		{
			name: "truncated JWT keeps no secret suffix",
			in:   `tap stdout +500: {"authStatus":{"authToken":"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ1c2VyLTE`,
			want: []string{`[redacted-jwt]`},
		},
		{
			name: "ordinary diagnostics survive",
			in:   `run pid=1234 args=["app-server"] childPid=99 endpoint=ws://127.0.0.1:57075 includeToken=true`,
			want: []string{`run pid=1234`, `endpoint=ws://127.0.0.1:57075`, `includeToken=true`},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := redactDiagnostic(test.in)
			for _, fragment := range test.want {
				if !strings.Contains(got, fragment) {
					t.Fatalf("redacted line %q is missing %q", got, fragment)
				}
			}
			for _, secret := range []string{jwt, `"authToken":"e`, "Bearer abcdefghijklmnop"} {
				if strings.Contains(test.in, secret) && strings.Contains(got, secret) {
					t.Fatalf("redacted line still carries %q: %q", secret, got)
				}
			}
			if again := redactDiagnostic(got); again != got {
				t.Fatalf("redaction is not idempotent: %q", again)
			}
		})
	}
}

// TestRedactDiagnosticLineNeverKeepsToken checks the concrete production leak:
// a mirrored getAuthStatus response must not retain its authToken anywhere.
func TestRedactDiagnosticLineNeverKeepsToken(t *testing.T) {
	line := `tap stdout +820: {"id":3,"result":{"authToken":"eyJhbGciOiJIUzI1NiJ9.eyJlbWFpbCI6Im5ld0BleGFtcGxlLmNvbSJ9.sLnQ-signature","account":{"id":"acct-1"},"plan":"plus"}}`
	got := redactDiagnostic(line)
	for _, fragment := range []string{"eyJ", "acct-1", `[redacted]`} {
		if !strings.Contains(got, fragment) && fragment != "eyJ" {
			t.Fatalf("redaction removed too much: %q", got)
		}
	}
	if strings.Contains(got, "eyJ") {
		t.Fatalf("mirrored authToken survived redaction: %q", got)
	}
	if !strings.Contains(got, `"authToken":"[redacted]"`) {
		t.Fatalf("authToken field was not replaced: %q", got)
	}
}
