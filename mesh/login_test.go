package mesh

import (
	"github.com/jubaew/streammesh/internal/testkey"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type memoryStore map[string]string

func (m memoryStore) ReadLogin(host, id string) string { return m[host+"|"+id] }
func (m memoryStore) SaveLogin(host, id, code string)  { m[host+"|"+id] = code }
func TestTrialStorage22(t *testing.T) {
	mem := memoryStore{}
	SetLoginStore(mem)
	defer SetLoginStore(nil)
	const code = "012345678901"
	if _, err := InstallSigner(testkey.New()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"1234567890abcdef", "abcdef1234567890"} {
		func() {
			expected := ""
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-Mesh-Legacy") != expected {
					t.Error("incorrect code scope")
				}
				w.Header().Set("X-Mesh-Login", code)
			}))
			defer server.Close()
			for i := 0; i < 2; i++ {
				req, _ := http.NewRequest("POST", server.URL+"/tune", strings.NewReader("body"))
				req.Header.Set("X-Mesh-Device", id)
				resp, err := sendTune(server.Client(), req, "body")
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.Header.Get("X-Mesh-Login") != "" || mem.ReadLogin(req.URL.Host, id) != code {
					t.Fatal("storage failure")
				}
				expected = code
			}
		}()
	}
}
