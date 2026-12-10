package main

import "testing"

// An empty ADDRESS_HEADER must mean "no proxy", never a header anyone can write themselves.
func TestAddressHeaderSetting(t *testing.T) {
	t.Setenv("SUPABASE_URL", "http://db.example")
	t.Setenv("SUPABASE_PUBLISHABLE_KEY", "key")
	for _, c := range []struct{ value, want string }{
		{"", ""}, {"  ", ""}, {"none", ""}, {"NONE", ""},
		{"X-Forwarded-For", "X-Forwarded-For"}, {" CF-Connecting-IP ", "CF-Connecting-IP"},
	} {
		t.Setenv("ADDRESS_HEADER", c.value)
		cfg, err := loadConfig()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.AddressHeader != c.want {
			t.Errorf("ADDRESS_HEADER=%q: got %q, want %q", c.value, cfg.AddressHeader, c.want)
		}
	}
}
