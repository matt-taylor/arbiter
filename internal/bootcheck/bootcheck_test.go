package bootcheck

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// A trimmed `openresty -T` dump: file headers are comments, names span lines,
// the default server uses `_`, and a commented-out server_name is ignored.
const dump = `# configuration file /etc/nginx/nginx.conf:
http {
    include conf.d/*.conf;
}
# configuration file /etc/nginx/conf.d/default.conf:
server {
    listen 8080 default_server;
    server_name _;
    return 421 "exodus nginx: unknown host\n";
}
# configuration file /etc/nginx/sites/gatekeeper.conf:
server {
    listen 8080;
    server_name gatekeeper.domostack.dev;  # tunnel name
    # server_name gatekeeper.lan.home.arpa;
}
server { listen 8080; server_name Echo.domostack.dev
                                 www.echo.domostack.dev; }
server { server_name arbiter.domostack.dev killswitch.domostack.dev ""; }
map $host $gk_base { default https://gatekeeper.domostack.dev; }
`

func TestParseNginxConfig(t *testing.T) {
	got, err := ParseNginxConfig(strings.NewReader(dump))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"arbiter.domostack.dev",
		"echo.domostack.dev",
		"gatekeeper.domostack.dev",
		"killswitch.domostack.dev",
		"www.echo.domostack.dev",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
}

func TestParseList(t *testing.T) {
	got, err := ParseList(strings.NewReader("# routed\nEcho.domostack.dev\n\n_\necho.domostack.dev\narbiter.domostack.dev\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"arbiter.domostack.dev", "echo.domostack.dev"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v want %v", got, want)
	}
}

func TestCheck(t *testing.T) {
	policies := map[string]bool{"echo.domostack.dev": true, "gatekeeper.domostack.dev": true}
	lookup := func(h string) (bool, error) { return policies[h], nil }
	names := []string{"echo.domostack.dev", "www.echo.domostack.dev", "arbiter.domostack.dev", "~^(.+)\\.domostack\\.dev$", "*.domostack.dev", "gatekeeper.domostack.dev"}

	res, err := Check(names, lookup)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Status{}
	for _, r := range res {
		got[r.Name] = r.Status
	}
	want := map[string]Status{
		"echo.domostack.dev":        StatusOK,
		"www.echo.domostack.dev":    StatusOK, // www. stripped, as the engine does
		"arbiter.domostack.dev":     StatusNoPolicy,
		"~^(.+)\\.domostack\\.dev$": StatusUncheckable,
		"*.domostack.dev":           StatusUncheckable,
		"gatekeeper.domostack.dev":  StatusOK,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
	if Failed(res) != 3 {
		t.Errorf("failed = %d, want 3", Failed(res))
	}
}

func TestCheck_LookupErrorStops(t *testing.T) {
	_, err := Check([]string{"a.domostack.dev"}, func(string) (bool, error) { return false, errors.New("db gone") })
	if err == nil {
		t.Fatal("want error")
	}
}
