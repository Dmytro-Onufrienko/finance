package views

import (
	"context"
	"testing"
)

func TestURL(t *testing.T) {
	for _, tc := range []struct{ base, in, want string }{
		{"", "/", "/"},
		{"", "/login", "/login"},
		{"", "login", "/login"},
		{"/finance", "/", "/finance/"},
		{"/finance", "/login", "/finance/login"},
		{"/finance", "static/x.js", "/finance/static/x.js"},
	} {
		ctx := WithEnv(context.Background(), &Env{Base: tc.base})
		if got := URL(ctx, tc.in); got != tc.want {
			t.Errorf("URL(%q, %q) = %q, want %q", tc.base, tc.in, got, tc.want)
		}
	}
}

func TestAsset(t *testing.T) {
	ctx := WithEnv(context.Background(), &Env{Base: "/finance", Assets: map[string]string{"css/app.css": "abc"}})
	if got := Asset(ctx, "css/app.css"); got != "/finance/static/css/app.css?v=abc" {
		t.Fatal(got)
	}
	if got := Asset(ctx, "/missing.js"); got != "/finance/static/missing.js" {
		t.Fatal(got)
	}
}
