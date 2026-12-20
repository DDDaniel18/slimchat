package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRotateLog(t *testing.T) {
	p := filepath.Join(t.TempDir(), "slimchat.log")
	os.WriteFile(p, make([]byte, 10), 0o644)
	rotateLog(p, 100)
	if _, err := os.Stat(p); err != nil {
		t.Fatal("small log was moved")
	}
	os.WriteFile(p+".old", []byte("older"), 0o644)
	os.WriteFile(p, make([]byte, 200), 0o644)
	rotateLog(p, 100)
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("big log not moved")
	}
	if st, _ := os.Stat(p + ".old"); st == nil || st.Size() != 200 {
		t.Fatal("old log not replaced")
	}
}
