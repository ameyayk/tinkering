package password

import (
	"strings"
	"testing"
)

func TestHashVerify(t *testing.T) {
	h, err := HashWithIterations("correct horse battery staple", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "pbkdf2-sha256$1000$") {
		t.Fatalf("unexpected encoding %q", h)
	}
	if !Verify(h, "correct horse battery staple") {
		t.Fatal("Verify rejected the right password")
	}
	if Verify(h, "correct horse battery stapl") {
		t.Fatal("Verify accepted a wrong password")
	}
	h2, _ := HashWithIterations("correct horse battery staple", 1000)
	if h == h2 {
		t.Fatal("two hashes of the same password must differ (random salt)")
	}
}

func TestVerifyMalformed(t *testing.T) {
	for _, h := range []string{
		"",
		"bcrypt$x",
		"pbkdf2-sha256$abc$c2FsdA$a2V5",
		"pbkdf2-sha256$0$c2FsdA$a2V5",
		"pbkdf2-sha256$999999999$c2FsdA$a2V5", // over the iteration cap
		"pbkdf2-sha256$1000$!!$a2V5",
		"pbkdf2-sha256$1000$c2FsdA$",
	} {
		if Verify(h, "pw") {
			t.Errorf("Verify(%q) = true", h)
		}
	}
}
