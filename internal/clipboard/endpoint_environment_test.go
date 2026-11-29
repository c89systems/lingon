package clipboard

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func inheritClipboardEnv(t *testing.T, endpoint *Endpoint) {
	t.Helper()
	for _, entry := range endpoint.Env(nil) {
		key, value, _ := strings.Cut(entry, "=")
		t.Setenv(key, value)
	}
}

func TestPrivateClipboardEnvironmentCreatesIndependentDescendants(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	parent, err := NewEndpoint(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	for generation := range 3 {
		inheritClipboardEnv(t, parent)
		child, err := NewEndpointFromEnv(ctx, EndpointInherit)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = child.Close() })
		if parent.Display == child.Display || parent.Authority == child.Authority {
			t.Fatalf("generation %d inherited its parent's clipboard", generation)
		}
		parentImage, childImage := testImage(t, "image/png", false), testImage(t, "image/jpeg", false)
		if err := parent.Set(ctx, parentImage); err != nil {
			t.Fatal(err)
		}
		if err := child.Set(ctx, childImage); err != nil {
			t.Fatal(err)
		}
		assertImage := func(endpoint *Endpoint, expected Image) {
			t.Helper()
			got, err := (&X11{Display: endpoint.Display, Authority: endpoint.Authority}).ReadTarget(ctx, expected.MIME)
			if err != nil || got.MIME != expected.MIME || !bytes.Equal(got.Data, expected.Data) {
				t.Fatalf("generation %d clipboard: mime=%q err=%v", generation, got.MIME, err)
			}
		}
		assertImage(parent, parentImage)
		assertImage(child, childImage)
		if err := parent.Close(); err != nil {
			t.Fatal(err)
		}
		assertImage(child, childImage)
		if err := child.Set(ctx, parentImage); err != nil {
			t.Fatal("child paste after parent exit:", err)
		}
		assertImage(child, parentImage)
		parent = child
	}
}

func TestClipboardEnvironmentPreservesExternalOverrides(t *testing.T) {
	for _, override := range []string{"unmarked", "display", "authority", "unset authority"} {
		t.Run(override, func(t *testing.T) {
			t.Setenv("DISPLAY", "127.0.0.1:12345")
			t.Setenv("XAUTHORITY", "/fixture/private-authority")
			t.Setenv(privateDisplayEnv, "127.0.0.1:12345")
			t.Setenv(privateAuthorityEnv, "/fixture/private-authority")
			switch override {
			case "unmarked":
				t.Setenv(privateDisplayEnv, "")
				t.Setenv(privateAuthorityEnv, "")
			case "display":
				t.Setenv("DISPLAY", ":12346")
			case "authority":
				t.Setenv("XAUTHORITY", "/fixture/external-authority")
			case "unset authority":
				if err := os.Unsetenv("XAUTHORITY"); err != nil {
					t.Fatal(err)
				}
			}
			display, authority := os.Getenv("DISPLAY"), os.Getenv("XAUTHORITY")
			endpoint, err := NewEndpointFromEnv(t.Context(), EndpointInherit)
			if err != nil {
				t.Fatal(err)
			}
			defer endpoint.Close()
			if endpoint.Display != display || endpoint.Authority != authority {
				t.Fatalf("external clipboard changed: %+v", endpoint)
			}
			inheritClipboardEnv(t, endpoint)
			if os.Getenv(privateDisplayEnv) != "" || os.Getenv(privateAuthorityEnv) != "" {
				t.Fatal("external environment retained stale private endpoint markers")
			}
			if _, set := os.LookupEnv("XAUTHORITY"); override == "unset authority" && set {
				t.Fatal("default Xauthority lookup disabled")
			}
		})
	}
}

func TestExternalClipboardRequiresExternalDisplay(t *testing.T) {
	t.Setenv("DISPLAY", "")
	t.Run("missing", func(t *testing.T) {
		endpoint, err := NewEndpointFromEnv(t.Context(), EndpointExternal)
		if err == nil {
			_ = endpoint.Close()
			t.Fatal("external clipboard accepted an unset display")
		}
	})
	t.Run("private parent", func(t *testing.T) {
		parent, err := NewEndpoint(t.Context(), "", "")
		if err != nil {
			t.Fatal(err)
		}
		defer parent.Close()
		inheritClipboardEnv(t, parent)
		endpoint, err := NewEndpointFromEnv(t.Context(), EndpointExternal)
		if err == nil {
			_ = endpoint.Close()
			t.Fatal("external clipboard accepted the parent's private display")
		}
	})
}
