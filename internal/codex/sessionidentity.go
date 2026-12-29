package codex

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"

	"github.com/newo-ether/filo/internal/protocol"
)

// Desktop and CLI share data identity only within the same verified store.
// An execution owner supplies its own binding and grants independently.
func sessionIdentity(scope, id string) []byte {
	data, _ := json.Marshal([3]string{"codex", scope, id})
	return data
}

func identityDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func CanonicalSessionRef(scope, id string) string {
	return identityDigest(sessionIdentity(scope, id))
}

// ReadIdentity preserves the original observation binding. It grants no operations.
func ReadIdentity(scope, id string) protocol.SessionAccess {
	data := sessionIdentity(scope, id)
	return protocol.SessionAccess{
		NativeScopeID:       scope,
		CanonicalSessionRef: identityDigest(data),
		Binding:             identityDigest(append([]byte("codex-cli-read-only:"), data...)),
	}
}
