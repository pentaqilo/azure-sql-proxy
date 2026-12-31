package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/pflag"
)

func TestSwitchForms(t *testing.T) {
	for _, o := range options {
		initial, isBool := o.initial.(bool)
		if !isBool {
			continue
		}
		if initial != (o.name == "auto-entra-authn" || o.name == "local-tls") {
			t.Fatal(o.name, initial)
		}
		for _, tc := range []struct {
			value string
			want  bool
		}{
			{"", true}, {"=ON", true}, {" off", false}, {"=false", false}, {" true", true}, {"=off", false}, {" on", true}, {" false", false}, {"=true", true},
		} {
			fs := pflag.NewFlagSet("test", pflag.ContinueOnError)
			registerOptions(fs)
			args := strings.Fields("--" + o.name + tc.value + " example.database.windows.net")
			if err := fs.Parse(switchArgs(fs, args)); err != nil {
				t.Fatal(err)
			}
			got, err := fs.GetBool(o.name)
			if err != nil || got != tc.want || fs.NArg() != 1 || fs.Arg(0) != "example.database.windows.net" {
				t.Fatal(args, got, err, fs.Args())
			}
		}
	}
}

func TestSwitchPrecedence(t *testing.T) {
	for ext, body := range map[string]string{
		"yaml": "private-ip: off\nauto-entra-authn: false\n",
		"toml": "private-ip = \"off\"\nauto-entra-authn = false\n",
		"json": `{"private-ip":"off","auto-entra-authn":false}`,
	} {
		t.Run(ext, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "proxy."+ext)
			if err := os.WriteFile(file, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			for _, k := range []string{"AZSQL_PROXY_PRIVATE_IP", "AZSQL_PROXY_AUTO_ENTRA_AUTHN"} {
				t.Setenv(k, "")
				if err := os.Unsetenv(k); err != nil {
					t.Fatal(err)
				}
			}
			parse := func(extra ...string) settings {
				fs := pflag.NewFlagSet("test", pflag.ContinueOnError)
				g := registerOptions(fs)
				args := append([]string{"--config-file", file, "example.database.windows.net"}, extra...)
				if err := fs.Parse(switchArgs(fs, args)); err != nil {
					t.Fatal(err)
				}
				return mergedConfigs(fs, g)[0]
			}
			if s := parse(); s.yes("private-ip") || s.yes("auto-entra-authn") {
				t.Fatal("file should override defaults")
			}
			t.Setenv("AZSQL_PROXY_PRIVATE_IP", "ON")
			t.Setenv("AZSQL_PROXY_AUTO_ENTRA_AUTHN", "true")
			if s := parse(); !s.yes("private-ip") || !s.yes("auto-entra-authn") {
				t.Fatal("environment should override file")
			}
			if s := parse("--private-ip=off", "--auto-entra-authn", "false"); s.yes("private-ip") || s.yes("auto-entra-authn") {
				t.Fatal("CLI should override environment")
			}
		})
	}
}

func TestSwitchBoundaries(t *testing.T) {
	fs := pflag.NewFlagSet("test", pflag.ContinueOnError)
	registerOptions(fs)
	if err := fs.Parse(switchArgs(fs, []string{"--subscription", "off", "--", "--private-ip", "off"})); err != nil {
		t.Fatal(err)
	}
	if fs.Lookup("subscription").Value.String() != "off" || fs.NArg() != 2 || fs.Lookup("private-ip").Changed {
		t.Fatal("modified non-flag argument")
	}
	if _, err := parseSwitch("maybe"); err == nil {
		t.Fatal("invalid switch accepted")
	}
}

func TestOptionsDocumented(t *testing.T) {
	doc, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, table, found := strings.Cut(string(doc), "| Parameter | Description | Default value |")
	if !found {
		t.Fatal("missing README parameter table")
	}
	table, _, _ = strings.Cut(table, "\n\n")
	defaults := make(map[string]string)
	for _, line := range strings.Split(table, "\n") {
		if !strings.HasPrefix(line, "| `--") {
			continue
		}
		cells := strings.Split(line, "|")
		if len(cells) != 5 || strings.TrimSpace(cells[2]) == "" {
			t.Fatalf("invalid parameter row: %s", line)
		}
		name := strings.Trim(cells[1], " `")
		if _, duplicate := defaults[name]; duplicate {
			t.Fatalf("duplicate parameter: %s", name)
		}
		defaults[name] = strings.Trim(cells[3], " `")
	}
	if len(defaults) != len(options) {
		t.Errorf("got %d documented flags, want %d", len(defaults), len(options))
	}
	for _, o := range options {
		want := fmt.Sprint(o.initial)
		if want == "" {
			want = "unset"
		}
		if got := defaults["--"+o.name]; got != want {
			t.Errorf("--%s README default %q, want %q", o.name, got, want)
		}
	}
}

func TestNonInteractiveDefaults(t *testing.T) {
	for _, key := range []string{"LOCAL_AUTH", "LOCAL_PASSWORD", "LOCAL_PASSWORD_FILE", "AUTO_ENTRA_AUTHN", "CONFIG_FILE", "INSTANCE_CONNECTION_NAME"} {
		key = "AZSQL_PROXY_" + key
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	parse := func(args ...string) settings {
		fs := pflag.NewFlagSet("test", pflag.ContinueOnError)
		defaults := registerOptions(fs)
		if err := fs.Parse(switchArgs(fs, args)); err != nil {
			t.Fatal(err)
		}
		return mergedConfigs(fs, defaults)[0]
	}
	const host = "test.database.windows.net"
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{host, "--credential-source", "azure-cli", "--private-ip", "--socks5", "127.0.0.1:1055"}, "passwordless"},
		{[]string{host, "--local-password-file", "secret"}, "file"},
		{[]string{host, "--auto-entra-authn=off"}, "session"},
		{[]string{"test.mysql.database.azure.com"}, "session"},
		{[]string{"test.postgres.database.azure.com"}, "session"},
	} {
		if got := parse(tc.args...).str("local-auth"); got != tc.want {
			t.Fatal(tc.args, got)
		}
	}
	if _, err := localPassword(parse(host, "--local-auth=session")); err == nil {
		t.Fatal("missing password accepted")
	}
	if err := validateLocalAuth(parse(host, "--address", "0.0.0.0")); err == nil {
		t.Fatal("passwordless wildcard accepted")
	}
	t.Setenv("AZSQL_PROXY_LOCAL_PASSWORD", "secret")
	if got, err := localPassword(parse(host)); err != nil || got != "secret" {
		t.Fatal("configured password ignored", err)
	}
	if err := validateLocalAuth(parse(host, "--local-auth=passwordless")); err == nil {
		t.Fatal("explicit conflict accepted")
	}
}
