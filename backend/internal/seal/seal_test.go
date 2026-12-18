package seal

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestIdentityIsStableAndPrivate(t *testing.T) {
	p := filepath.Join(t.TempDir(), "node-identity")
	a, err := LoadIdentity(p)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(p)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode().Perm())
	}
	b, err := LoadIdentity(p)
	if err != nil {
		t.Fatal(err)
	}
	pa, pb := a.Public("n1"), b.Public("n1")
	if !bytes.Equal(pa.Ed, pb.Ed) || !bytes.Equal(pa.X, pb.X) {
		t.Fatal("identity changed across loads")
	}
	if err := pa.Verify("n1"); err != nil {
		t.Fatal(err)
	}
	if pa.Verify("n2") == nil {
		t.Fatal("statement must bind the node id")
	}
	if Fingerprint(pa.Ed) == "" || Fingerprint(pa.Ed) != Fingerprint(pb.Ed) {
		t.Fatal("fingerprint")
	}
}

func TestSealRoundTripAndBinding(t *testing.T) {
	dir := t.TempDir()
	r, _ := LoadIdentity(filepath.Join(dir, "r"))
	other, _ := LoadIdentity(filepath.Join(dir, "o"))
	ad := AD("account_secret", "acc1", "TOKEN", "nodeR", 5)
	ct, err := Seal(r.Public("nodeR").X, ad, []byte("s3cret"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(ct, []byte("s3cret")) {
		t.Fatal("plaintext in ciphertext")
	}
	if got, err := r.Open(ad, ct); err != nil || string(got) != "s3cret" {
		t.Fatalf("open: %q %v", got, err)
	}
	if _, err := other.Open(ad, ct); err == nil {
		t.Fatal("wrong recipient opened it")
	}
	for _, bad := range [][]byte{
		AD("account_secret", "acc2", "TOKEN", "nodeR", 5), // replay onto another row
		AD("account_secret", "acc1", "TOKEN", "nodeR", 6), // other version
		AD("account_secret", "acc1", "TOKEN", "nodeX", 5), // other recipient
	} {
		if _, err := r.Open(bad, ct); err == nil {
			t.Fatalf("opened with AD %s", bad)
		}
	}
	tam := append([]byte{}, ct...)
	tam[len(tam)-1] ^= 1
	if _, err := r.Open(ad, tam); err == nil {
		t.Fatal("tampered ciphertext opened")
	}
}
