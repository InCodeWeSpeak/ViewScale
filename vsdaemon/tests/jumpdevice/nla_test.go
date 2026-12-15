package jumpdevice_test

import (
	"encoding/asn1"
	"testing"

	"github.com/nakagami/grdp/protocol/nla"
)

// A server that will not go on with NLA answers with an error code and no
// token. It is read as a refusal naming the code, not indexed into: an
// empty NegoTokens used to panic and take the daemon with it.
func TestNLARefusalHasNoToken(t *testing.T) {
	logonFailure := int64(int32(-0x3FFFFF93)) // 0xC000006D, signed as the server sends it
	raw, err := asn1.Marshal(nla.TSRequest{Version: 6, ErrorCode: logonFailure})
	if err != nil {
		t.Fatal(err)
	}
	got, err := nla.DecodeDERTRequest(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.NegoTokens) != 0 {
		t.Fatalf("tokens: %d", len(got.NegoTokens))
	}
	if why := got.Refused("challenge").Error(); why != "NLA challenge refused: NTSTATUS 0xC000006D" {
		t.Fatalf("said %q", why)
	}
	if why := (&nla.TSRequest{Version: 6}).Refused("challenge").Error(); why != "NLA challenge refused" {
		t.Fatalf("said %q", why)
	}
}
