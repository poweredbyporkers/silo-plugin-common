package apierr

import (
	"errors"
	"fmt"
	"io"
	"net/http"
)

var (
	ErrUnauthorized = errors.New("unauthorized")
	ErrItemNotFound = errors.New("item not found")
)

type APIError struct {
	Server string
	Op     string
	Status int
	Body   string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%s %s: unexpected status %d: %s", e.Server, e.Op, e.Status, e.Body)
}

func CheckStatus(resp *http.Response, server, op string) error {
	if resp.StatusCode < 400 {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("%s %s: %w", server, op, ErrUnauthorized)
	case http.StatusNotFound:
		return fmt.Errorf("%s %s: %w", server, op, ErrItemNotFound)
	}
	return &APIError{Server: server, Op: op, Status: resp.StatusCode, Body: string(body)}
}
