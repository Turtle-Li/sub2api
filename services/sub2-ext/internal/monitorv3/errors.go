package monitorv3

import "net/http"

type monitorError struct {
	status          int
	reason, message string
}

func (e *monitorError) Error() string { return e.message }
func badRequest(reason, message string) *monitorError {
	return &monitorError{http.StatusBadRequest, reason, message}
}
func conflict(reason, message string) *monitorError {
	return &monitorError{http.StatusConflict, reason, message}
}
func notFound(reason, message string) *monitorError {
	return &monitorError{http.StatusNotFound, reason, message}
}
