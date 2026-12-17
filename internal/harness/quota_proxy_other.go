//go:build !darwin

package harness

import (
	"net/http"
	"net/url"
)

func quotaProxyEnv() map[string]string {
	return nil
}

func quotaHTTPProxyFunc(req *http.Request) (*url.URL, error) {
	return http.ProxyFromEnvironment(req)
}
