package cli

import (
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"azure-sql-proxy/internal/localtls"
)

var dir string

func state() {
	dir = os.Getenv("AZSQL_PROXY_HOME")
	if dir == "" {
		d, e := os.UserConfigDir()
		check(e)
		dir = filepath.Join(d, "azure-sql-proxy")
	}
	check(os.MkdirAll(dir, 0700))
	s, e := os.Lstat(dir)
	check(e)
	if !s.IsDir() || !privateAccess(dir, s) {
		check(fmt.Errorf("private directory required: %s", dir))
	}
}

func write(name string, b []byte) {
	f, e := os.CreateTemp(dir, "tmp")
	check(e)
	_, e = f.Write(b)
	check(e)
	check(f.Close())
	check(os.Rename(f.Name(), dir+"/"+name))
}

func cert(action string) {
	_, e := os.Stat(dir + "/server.pem")
	if action == "rotate" || os.IsNotExist(e) && action == "init" {
		files, err := localtls.GenerateFiles()
		check(err)
		for name, data := range files {
			write(name, data)
		}
	} else {
		check(e)
	}
	if action == "export" {
		b, e := os.ReadFile(dir + "/ca.pem")
		check(e)
		os.Stdout.Write(b)
	} else if action == "status" {
		b, e := os.ReadFile(dir + "/server.pem")
		check(e)
		p, _ := pem.Decode(b)
		if p == nil {
			check(fmt.Errorf("invalid certificate PEM"))
		}
		c, e := x509.ParseCertificate(p.Bytes)
		check(e)
		fmt.Println(dir, c.NotAfter)
	}
}

func secret(path string) string {
	if path == "" {
		path = dir + "/password"
		if _, e := os.Stat(path); os.IsNotExist(e) {
			b := make([]byte, 32)
			_, e = rand.Read(b)
			check(e)
			write("password", []byte(base64.RawURLEncoding.EncodeToString(b)))
		}
	}
	s, e := os.Lstat(path)
	check(e)
	if !s.Mode().IsRegular() || !privateAccess(path, s) {
		check(fmt.Errorf("expected 0600: %s", path))
	}
	b, e := os.ReadFile(path)
	check(e)
	v := strings.TrimRight(string(b), "\r\n")
	if v == "" {
		check(fmt.Errorf("empty password"))
	}
	return v
}
