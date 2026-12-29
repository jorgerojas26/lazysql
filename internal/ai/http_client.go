package ai

import (
	"errors"
	"net/http"
)

func newAIHTTPClient() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return errors.New("AI endpoint redirects are not allowed")
	}}
}
