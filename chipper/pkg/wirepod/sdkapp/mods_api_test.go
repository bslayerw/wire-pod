package sdkapp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
)

func TestConsoleFuncHelpers(t *testing.T) {
	if got := escapeConsoleStringArg(`Hello "Byron" + Friends` + "\n"); got != `Hello_Byron_\+_Friends` {
		t.Fatalf("unexpected escaped arg: %q", got)
	}
	if got := parseConsoleVarValue(" 25<br>\n"); got != "25" {
		t.Fatalf("unexpected parsed consolevar: %q", got)
	}
	if got := buildConsoleFuncBody("TriggerAlert", `1 Build_done`); got != `func=TriggerAlert&args=1 Build_done` {
		t.Fatalf("unexpected consolefunc body: %q", got)
	}
}

func TestCallConsoleFuncHTTP(t *testing.T) {
	var receivedBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/consolefunccall" {
			http.NotFound(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		receivedBody = string(b)
		_, _ = w.Write([]byte("Queued VectorMods PartyMode (durationSec=6)<br>\n"))
	}))
	defer srv.Close()

	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	out, err := callConsoleFuncHTTP(context.Background(), srv.Client(), u.Hostname(), port, "TriggerPartyMode", `6 Party_time!`)
	if err != nil {
		t.Fatalf("callConsoleFuncHTTP failed: %v", err)
	}
	if receivedBody != `func=TriggerPartyMode&args=6 Party_time!` {
		t.Fatalf("unexpected POST body: %q", receivedBody)
	}
	if out != "Queued VectorMods PartyMode (durationSec=6)" {
		t.Fatalf("unexpected response: %q", out)
	}
}
