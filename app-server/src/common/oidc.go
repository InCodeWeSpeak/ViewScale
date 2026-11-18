// Oidc: what the app server reads of an OpenID Connect provider before
// it sends anybody there.

package common

import (
	"context"
	"net/http"
	"strings"
)

// Discovery is a provider's description of itself, where OpenID Connect puts
// it.
type Discovery struct {
	Issuer                string
	AuthorizationEndpoint string
	TokenEndpoint         string
}

// Discover reads the issuer's description with calls, when the settings save its
// issuer and again on every sign-in through it. Every address in it is
// https.
func Discover(ctx context.Context, calls OutboundCaller, issuer string) (Discovery, error) {
	bad := Failed(http.StatusBadRequest, "OpenID Connect discovery", "no provider answers at sign_in.sso.issuer")
	ans, err := calls.Get(ctx, strings.TrimRight(issuer, "/")+"/.well-known/openid-configuration")
	if err != nil || !ans.OK {
		return Discovery{}, bad
	}
	var d Discovery
	for k, p := range map[string]*string{"issuer": &d.Issuer, "authorization_endpoint": &d.AuthorizationEndpoint, "token_endpoint": &d.TokenEndpoint} {
		s, _ := ans.Data[k].(string)
		if !strings.HasPrefix(s, "https://") {
			return Discovery{}, bad
		}
		*p = s
	}
	return d, nil
}
