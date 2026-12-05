package shoperrors

import "net/http"

type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string              { return e.Code }
func BadRequest(code, message string) error { return &Error{http.StatusBadRequest, code, message} }
func Conflict(code, message string) error   { return &Error{http.StatusConflict, code, message} }
func NotFound(code, message string) error   { return &Error{http.StatusNotFound, code, message} }
func Forbidden(code, message string) error  { return &Error{http.StatusForbidden, code, message} }
func ServiceUnavailable(code, message string) error {
	return &Error{http.StatusServiceUnavailable, code, message}
}
