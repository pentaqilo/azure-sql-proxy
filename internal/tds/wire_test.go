package tds

import (
	"bytes"
	"testing"
)

func TestFragment(t *testing.T) {
	b := bytes.Repeat([]byte{1, 2, 3}, 40000)
	var buf bytes.Buffer
	if Send(&buf, 16, b) != nil {
		t.Fatal()
	}
	got, e := Message(&buf, 16)
	if e != nil || !bytes.Equal(got, b) {
		t.Fatal(e)
	}
	if Option(Prelogin(3, true), 6) != 1 || Option(Prelogin(1, false), 1) != 1 {
		t.Fatal()
	}
}

func TestRedirect(t *testing.T) {
	if _, _, e := Response([]byte{0xe3, 1, 0, 20}, true); e == nil {
		t.Fatal()
	}
}

func FuzzLogin(f *testing.F) {
	f.Add(make([]byte, 94))
	f.Fuzz(func(t *testing.T, b []byte) {
		Authorize(b, "azure", "secret")
		Option(b, 1)
		Response(b, true)
		if len(b) >= 94 {
			le.PutUint32(b, uint32(len(b)))
			b[7] = 0x74
			Login(b, "localhost", "fake", true)
		}
	})
}

func TestLocalPassword(t *testing.T) {
	b := make([]byte, 94)
	le.PutUint16(b[40:], 94)
	le.PutUint16(b[42:], 5)
	b = append(b, Wide("azure")...)
	le.PutUint16(b[44:], uint16(len(b)))
	le.PutUint16(b[46:], 1)
	b = append(b, 0x24, 0xa5)
	if !Authorize(b, "azure", "\x18") || Authorize(b, "azure", "wrong") {
		t.Fatal("password check")
	}
}

func TestMalformed(t *testing.T) {
	for _, b := range [][]byte{{0xae}, {0xe3, 255, 255}, {0xae, 2, 255, 255, 255, 255}, {0xfd}} {
		if _, _, e := Response(b, true); e == nil {
			t.Fatal(b)
		}
	}
}

func TestLoginPreservesClientDatabase(t *testing.T) {
	for _, name := range []string{"", "client_choice", "Łódź_🌍"} {
		for _, token := range []string{"", "test-token"} {
			input := make([]byte, 94)
			input[7] = 0x74
			expected := Wide(name)
			le.PutUint16(input[68:], uint16(len(input)))
			le.PutUint16(input[70:], uint16(len(expected)/2))
			input = append(input, expected...)
			le.PutUint32(input, uint32(len(input)))
			host := "example.database.windows.net"
			out, err := Login(input, host, token, true)
			if err != nil {
				t.Fatal(err)
			}
			got, err := field(out, 68)
			if err != nil || !bytes.Equal(got, expected) {
				t.Fatalf("database %q changed, Entra=%t: %v", name, token != "", err)
			}
			server, err := field(out, 52)
			if err != nil || !bytes.Equal(server, Wide(host)) {
				t.Fatal("logical server missing")
			}
		}
	}
}
