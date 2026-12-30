package sshrunner

import (
	"strings"
	"testing"

	"lrssh/internal/config"
)

func baseCfg() *config.Config {
	return &config.Config{
		Server: config.Server{
			Host: "b.example.com", Port: 22, User: "tunnel",
			IdentityFile: "key", KnownHostsFile: "kh",
		},
		Forwards: []config.Forward{{Remote: 7022, Local: 22, LocalHost: "localhost"}},
		SSHPath:  "ssh",
	}
}

func TestBuildArgs_Direct(t *testing.T) {
	args := strings.Join(BuildArgs(baseCfg()), " ")
	for _, want := range []string{
		"-N", "-T", "ExitOnForwardFailure=yes", "StrictHostKeyChecking=yes",
		"BatchMode=yes", "-R localhost:7022:localhost:22", "tunnel@b.example.com",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("缺少 %q；得到: %s", want, args)
		}
	}
	if strings.Contains(args, "ProxyCommand") {
		t.Errorf("直連模式不應含 ProxyCommand: %s", args)
	}
}

func TestBuildArgs_WSS(t *testing.T) {
	selfExe = func() string { return `C:\path\lrssh.exe` }
	defer func() { selfExe = func() string { return "lrssh" } }()

	c := baseCfg()
	c.Server.WSSURL = "wss://b.example.com/tunnel"
	c.Server.WSSInsecure = true
	args := BuildArgs(c)

	var proxy string
	for _, a := range args {
		if strings.HasPrefix(a, "ProxyCommand=") {
			proxy = a
		}
	}
	if proxy == "" {
		t.Fatalf("WSS 模式應含 ProxyCommand；得到: %v", args)
	}
	for _, want := range []string{
		`"C:\path\lrssh.exe"`, "--wstunnel", "wss://b.example.com/tunnel", "--insecure",
	} {
		if !strings.Contains(proxy, want) {
			t.Errorf("ProxyCommand 缺少 %q；得到: %s", want, proxy)
		}
	}
}

func TestBuildArgs_PathEscaping(t *testing.T) {
	c := baseCfg()
	c.Server.KnownHostsFile = "/cfg/John Doe/100%d/known_hosts"
	c.Server.IdentityFile = "/cfg/John Doe/100%d/key"
	args := strings.Join(BuildArgs(c), "\n")
	for _, want := range []string{
		`UserKnownHostsFile="/cfg/John Doe/100%%d/known_hosts"`,
		`IdentityFile="/cfg/John Doe/100%%d/key"`,
	} {
		if !strings.Contains(args, want) {
			t.Errorf("缺少 %s；得到:\n%s", want, args)
		}
	}
}
