package aws

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSCIMServiceNeverPrintsItsToken pins that a SCIMService can be printed or
// logged in any form without exposing the bearer token, while the token is
// still sent on the wire.
func TestSCIMServiceNeverPrintsItsToken(t *testing.T) {
	const token = "SENTINEL-scim-token-0123456789"

	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/scim+json")
		_, _ = w.Write([]byte(`{"schemas":["urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"]}`))
	}))
	t.Cleanup(srv.Close)

	svc, err := NewSCIMService(srv.Client(), srv.URL, token)
	if err != nil {
		t.Fatalf("NewSCIMService: %v", err)
	}

	var out bytes.Buffer
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%x"} {
		fmt.Fprintf(&out, verb+"\n", svc)
		fmt.Fprintf(&out, verb+"\n", *svc)
	}
	slog.New(slog.NewJSONHandler(&out, nil)).Info("svc", "svc", svc, "value", *svc)
	slog.New(slog.NewTextHandler(&out, nil)).Info("svc", "svc", svc, "value", *svc)

	if strings.Contains(out.String(), token) || strings.Contains(out.String(), fmt.Sprintf("%x", token)) {
		t.Fatalf("the SCIM service printed its token:\n%s", out.String())
	}

	if _, err := svc.ServiceProviderConfig(t.Context()); err != nil {
		t.Fatalf("ServiceProviderConfig: %v", err)
	}
	if want := "Bearer " + token; gotAuth != want {
		t.Errorf("Authorization header = %q, want %q", gotAuth, want)
	}
}
