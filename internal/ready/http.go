package ready

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
)

// HTTP succeeds when a GET on the URL answers with a code from 200 to 399. A
// redirect is an answer and is not followed: its target may be a login page on
// another machine.
func HTTP(address string) Check {
	shown := address
	local := false
	if u, err := url.Parse(address); err == nil {
		shown = u.Redacted()
		ip := net.ParseIP(u.Hostname())
		local = u.Hostname() == "localhost" || (ip != nil && ip.IsLoopback())
	}
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			DisableKeepAlives: true,
			// The certificate of a local dev server is nearly always self-signed.
			TLSClientConfig: &tls.Config{InsecureSkipVerify: local},
		},
	}
	return Func(func(ctx context.Context) error {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return err
		}
		response, err := client.Do(request)
		var certificate *tls.CertificateVerificationError
		switch {
		case errors.As(err, &certificate):
			return fmt.Errorf("%s has a certificate that is not trusted", shown)
		case err != nil:
			return fmt.Errorf("%s does not answer", shown)
		}
		response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode > 399 {
			return fmt.Errorf("%s answers with code %d", shown, response.StatusCode)
		}
		return nil
	})
}
