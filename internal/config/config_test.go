package config

import "testing"

func TestDefaults(t *testing.T) {
	t.Setenv("SPOTPP_DATA_DIR", "")
	t.Setenv("SPOTPP_PORT", "")
	c, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	// 8384 sits next to Spottarr (8383) so both can run on one host.
	if c.Port != 8384 || c.DataDir != "/data" || c.Addr() != ":8384" {
		t.Fatalf("unexpected defaults: %+v", c)
	}
}

func TestPortValidation(t *testing.T) {
	for _, v := range []string{"abc", "0", "70000"} {
		t.Setenv("SPOTPP_PORT", v)
		if _, err := FromEnv(); err == nil {
			t.Errorf("SPOTPP_PORT=%q: expected an error", v)
		}
	}
	t.Setenv("SPOTPP_PORT", "9000")
	if c, err := FromEnv(); err != nil || c.Port != 9000 {
		t.Fatalf("SPOTPP_PORT=9000: got %+v, %v", c, err)
	}
}
