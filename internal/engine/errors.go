package engine

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// Code is a stable identifier the UI translates into a message.
type Code string

const (
	CodeNetwork     Code = "network"
	CodeHTTP        Code = "http"
	CodeLinkExpired Code = "link_expired"
	CodeChanged     Code = "changed"
	CodeDiskFull    Code = "disk_full"
	CodeFile        Code = "file"
	CodeHash        Code = "hash_mismatch"
	CodeProtected   Code = "protected"
	CodeLive        Code = "live_stream"
	CodeBadLink     Code = "bad_link"
	CodeDifferent   Code = "different_file"
	CodeLogin       Code = "login" // the site wants a name and a password
)

// Error is a failure that ends a download.
type Error struct {
	Code   Code
	Status int
	Err    error
}

func (e *Error) Error() string {
	switch {
	case e.Err != nil:
		return fmt.Sprintf("%s: %v", e.Code, e.Err)
	case e.Status != 0:
		return fmt.Sprintf("%s: HTTP %d", e.Code, e.Status)
	}
	return string(e.Code)
}

func (e *Error) Unwrap() error { return e.Err }

func fatal(code Code, err error) *Error { return &Error{Code: code, Err: err} }

// CodeOf extracts the code from any error returned by this package.
func CodeOf(err error) Code {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return CodeNetwork
}

// statusError is a non-2xx answer; the worker decides whether it is fatal.
type statusError struct {
	status     int
	code       Code
	retryAfter time.Duration
}

func (e *statusError) Error() string { return "HTTP " + strconv.Itoa(e.status) }

// refused reports statuses servers use to say "no more connections".
func (e *statusError) refused() bool {
	switch e.status {
	case http.StatusTooManyRequests, http.StatusServiceUnavailable, http.StatusForbidden:
		return true
	}
	return false
}

// expired reports statuses that mean the link itself no longer works.
func (e *statusError) expired() bool {
	switch e.status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusGone:
		return true
	}
	return false
}

var (
	errStall     = errors.New("connection stalled")
	errValidator = errors.New("server sent a different version of the file")
	errEmptyBody = errors.New("server closed the connection without data")
)

func parseRetryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	if s, err := strconv.Atoi(v); err == nil && s >= 0 {
		return min(time.Duration(s)*time.Second, time.Minute)
	}
	if at, err := http.ParseTime(v); err == nil {
		return max(0, min(time.Until(at), time.Minute))
	}
	return 0
}
