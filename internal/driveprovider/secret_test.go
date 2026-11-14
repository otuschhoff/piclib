package driveprovider

import (
	"bytes"
	"testing"
	"time"
)

func TestSessionProtectedSecretRoundTrip(t *testing.T) {
	t.Parallel()
	o, _ := NewOAuth(testConfig(t), nil)
	s := &Session{oauth: o, access: "access-secret", refresh: "refresh-secret", expires: time.Now().Add(time.Hour)}
	b, err := s.MarshalSecret()
	if err != nil {
		t.Fatal(err)
	}
	restored, err := o.Restore(b)
	if err != nil {
		t.Fatal(err)
	}
	if restored.access != s.access || restored.refresh != s.refresh || restored.oauth != o {
		t.Fatal("secret roundtrip mismatch")
	}
	for _, tt := range []struct {
		name string
		data []byte
	}{
		{"wrong client", bytes.ReplaceAll(b, []byte("test.apps.googleusercontent.com"), []byte("other.apps.googleusercontent.com"))},
		{"wrong scope", bytes.ReplaceAll(b, []byte(Scope), []byte("broad-scope"))},
		{"malformed", []byte("refresh-secret")},
		{"oversize", bytes.Repeat([]byte("x"), 65537)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := o.Restore(tt.data)
			kindIs(t, err, Auth)
		})
	}
	s.Close()
	_, err = s.MarshalSecret()
	kindIs(t, err, Auth)
}
