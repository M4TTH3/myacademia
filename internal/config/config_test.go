package config

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

const testPassword = "made-up-test-password-41"

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

var goodEnv = env(map[string]string{EnvUsername: "alice", EnvPassword: testPassword})

func TestLoadDefaults(t *testing.T) {
	c, err := Load(nil, goodEnv, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != "127.0.0.1:8080" || c.DataDir != "./data" || c.FrontendDir != "./web/dist" ||
		c.SyncInterval != 5*time.Minute || c.MaxUploadMB != 256 || c.PlainHTTP || c.TrustedProxies != nil {
		t.Fatalf("defaults: %+v", c)
	}
	if c.Username != "alice" || c.Password.Reveal() != testPassword {
		t.Fatal("credentials not read from the environment")
	}
}

func TestLoadFlags(t *testing.T) {
	c, err := Load([]string{
		"-listen", ":9000", "-data", "/srv/data", "-frontend", "/srv/web",
		"-sync-interval", "90s", "-plain-http", "-trusted-proxies", "10.0.0.0/8, 172.18.0.2,::1",
		"-max-upload-mb", "64",
	}, goodEnv, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":9000" || c.DataDir != "/srv/data" || c.FrontendDir != "/srv/web" ||
		c.SyncInterval != 90*time.Second || c.MaxUploadMB != 64 || !c.PlainHTTP {
		t.Fatalf("flags: %+v", c)
	}
	var got []string
	for _, p := range c.TrustedProxies {
		got = append(got, p.String())
	}
	if strings.Join(got, " ") != "10.0.0.0/8 172.18.0.2/32 ::1/128" {
		t.Fatalf("trusted proxies = %v", got)
	}
}

func TestLoadRefuses(t *testing.T) {
	cases := map[string]struct {
		args []string
		env  map[string]string
	}{
		"no username":     {nil, map[string]string{EnvPassword: testPassword}},
		"empty username":  {nil, map[string]string{EnvUsername: "", EnvPassword: testPassword}},
		"no password":     {nil, map[string]string{EnvUsername: "alice"}},
		"empty password":  {nil, map[string]string{EnvUsername: "alice", EnvPassword: ""}},
		"zero interval":   {[]string{"-sync-interval", "0s"}, nil},
		"zero upload":     {[]string{"-max-upload-mb", "0"}, nil},
		"bad proxy":       {[]string{"-trusted-proxies", "proxy.local"}, nil},
		"stray argument":  {[]string{"serve"}, nil},
		"unknown flag":    {[]string{"-password", testPassword}, nil},
		"empty data path": {[]string{"-data", ""}, nil},
	}
	for name, tc := range cases {
		e := goodEnv
		if tc.env != nil {
			e = env(tc.env)
		}
		var out strings.Builder
		_, err := Load(tc.args, e, &out)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if name == "unknown flag" {
			continue // the flag package echoes its own arguments
		}
		if strings.Contains(err.Error(), testPassword) || strings.Contains(out.String(), testPassword) {
			t.Errorf("%s: error mentions the password", name)
		}
	}
}

func TestSecretNeverPrints(t *testing.T) {
	c, err := Load(nil, goodEnv, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	var outputs []string
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%10.3s"} {
		outputs = append(outputs, fmt.Sprintf(verb, c), fmt.Sprintf(verb, c.Password))
	}
	outputs = append(outputs, fmt.Sprint(c), fmt.Sprintln(c.Password))
	j, _ := json.Marshal(c)
	outputs = append(outputs, string(j))
	var logged strings.Builder
	slog.New(slog.NewJSONHandler(&logged, nil)).Info("config", "cfg", c, "pw", c.Password)
	slog.New(slog.NewTextHandler(&logged, nil)).Info("config", "cfg", c, "pw", c.Password)
	outputs = append(outputs, logged.String())

	hexPW := fmt.Sprintf("%x", testPassword)
	for _, o := range outputs {
		if strings.Contains(o, testPassword) || strings.Contains(o, hexPW) {
			t.Fatalf("password printed: %s", o)
		}
	}
}
