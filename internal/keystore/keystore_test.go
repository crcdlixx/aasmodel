package keystore

import (
	"testing"
	"time"
)

func TestVerify(t *testing.T) {
	s, err := InitFile(t.TempDir() + "/keys.json")
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := s.CreateKey("test", nowUTC(), 100, false)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Verify(key) {
		t.Fatal("expected verify ok")
	}
	if s.Verify(key + "x") {
		t.Fatal("expected verify fail")
	}
}

func TestDebit(t *testing.T) {
	s, err := InitFile(t.TempDir() + "/keys.json")
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := s.CreateKey("bill", nowUTC(), 10, false)
	if err != nil {
		t.Fatal(err)
	}
	if bal, ok := s.Debit(key, 3); !ok || bal != 7 {
		t.Fatalf("got (%v,%v), want (7,true)", bal, ok)
	}
	if bal, ok := s.Debit(key, 99); !ok || bal != -92 {
		t.Fatalf("got (%v,%v), want (-92,true)", bal, ok)
	}
}

func nowUTC() (t time.Time) { return time.Now().UTC() }
