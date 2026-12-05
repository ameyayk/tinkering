package aerospike

import (
	"os"
	"testing"
	"time"

	as "github.com/aerospike/aerospike-client-go/v8"

	"todoapp/internal/revocation"
	"todoapp/internal/store/storetest"
)

// These run without a cluster.

func TestBinRoundTrip(t *testing.T) {
	ref := time.Now().UTC().Truncate(time.Millisecond)
	tok := revocation.TokenEntry{TokenID: "t", UserID: "u", Reason: "r", RevokedBy: "a", RevokedAt: ref, ExpiresAt: ref.Add(time.Hour)}
	if got := tokenFromBins(tokenBins(tok)); got != tok {
		t.Errorf("token round trip = %+v, want %+v", got, tok)
	}
	bare := revocation.TokenEntry{TokenID: "t", RevokedBy: "a", RevokedAt: ref, ExpiresAt: ref.Add(time.Hour)}
	bins := tokenBins(bare)
	if _, ok := bins[binReason]; ok {
		t.Error("empty reason must not be written as a bin")
	}
	if got := tokenFromBins(bins); got != bare {
		t.Errorf("bare token round trip = %+v", got)
	}

	usr := revocation.UserEntry{UserID: "u", RevokedBefore: ref.Truncate(time.Second), RevokedBy: "a", RevokedAt: ref, ExpiresAt: ref.Add(time.Hour)}
	if got := userFromBins(userBins(usr)); got != usr {
		t.Errorf("user round trip = %+v, want %+v", got, usr)
	}
}

func TestBinNamesFit(t *testing.T) {
	for _, n := range []string{binTokenID, binUserID, binReason, binRevokedBy, binRevokedAt, binExpiresAt, binRevokedBefore} {
		if len(n) > 15 {
			t.Errorf("bin name %q is longer than Aerospike's 15-character limit", n)
		}
	}
}

func TestIntBinTypes(t *testing.T) {
	bins := as.BinMap{"a": 5, "b": int64(6), "c": "x"}
	if intBin(bins, "a") != 5 || intBin(bins, "b") != 6 || intBin(bins, "c") != 0 || intBin(bins, "missing") != 0 {
		t.Fatal("intBin mishandles a type")
	}
}

func TestTTLSeconds(t *testing.T) {
	now := time.Now()
	tests := []struct {
		exp  time.Time
		want uint32
	}{
		{now.Add(16 * time.Minute), 960},
		{now.Add(1500 * time.Millisecond), 2}, // rounded up
		{now.Add(-time.Hour), 1},              // never 0 (= namespace default)
	}
	for _, tt := range tests {
		if got := ttlSeconds(tt.exp, now); got != tt.want {
			t.Errorf("ttlSeconds(%v) = %d, want %d", tt.exp.Sub(now), got, tt.want)
		}
	}
}

func TestParseHosts(t *testing.T) {
	hosts, err := parseHosts("a:3000, b:3100")
	if err != nil || len(hosts) != 2 || hosts[1].Name != "b" || hosts[1].Port != 3100 {
		t.Fatalf("parseHosts = %v, %v", hosts, err)
	}
	for _, bad := range []string{"", "a", "a:x", "a:0"} {
		if _, err := parseHosts(bad); err == nil {
			t.Errorf("parseHosts(%q) accepted", bad)
		}
	}
}

// TestContract runs the blacklist contract against a real cluster. It needs
// TEST_AEROSPIKE_HOSTS (e.g. 127.0.0.1:3000) and optionally
// TEST_AEROSPIKE_NAMESPACE (default "auth"). The test truncates both sets.
func TestContract(t *testing.T) {
	hosts := os.Getenv("TEST_AEROSPIKE_HOSTS")
	if hosts == "" {
		t.Skip("TEST_AEROSPIKE_HOSTS not set; see README (docker compose up)")
	}
	ns := os.Getenv("TEST_AEROSPIKE_NAMESPACE")
	if ns == "" {
		ns = "auth"
	}
	client, err := Connect(ClientConfig{Hosts: hosts})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)

	storetest.Revocations(t, func(t *testing.T) storetest.Blacklist {
		for _, set := range []string{SetTokens, SetUsers} {
			if err := client.Truncate(nil, ns, set, nil); err != nil {
				t.Fatal(err)
			}
		}
		// Truncation is asynchronous on the server; wait until the sets are empty.
		b := New(client, ns)
		deadline := time.Now().Add(5 * time.Second)
		for {
			snap, err := b.Snapshot(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if len(snap.Tokens) == 0 && len(snap.Users) == 0 {
				return b
			}
			if time.Now().After(deadline) {
				t.Fatal("sets not empty after truncate")
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
}
