package router

import (
	"bufio"
	"errors"
	"net"
	"net/http"
)

type responseWriter struct {
	http.ResponseWriter
	status    int
	bytes     int
	committed bool
}

func wrapResponseWriter(underlyingWriter http.ResponseWriter) *responseWriter {
	return &responseWriter{ResponseWriter: underlyingWriter, status: http.StatusOK}
}

func (writer *responseWriter) WriteHeader(statusCode int) {
	if writer.committed {
		return
	}
	writer.status = statusCode
	writer.committed = true
	writer.ResponseWriter.WriteHeader(statusCode)
}

func (writer *responseWriter) Write(bytePayload []byte) (int, error) {
	if !writer.committed {
		writer.WriteHeader(http.StatusOK)
	}
	bytesWritten, writeError := writer.ResponseWriter.Write(bytePayload)
	writer.bytes += bytesWritten
	return bytesWritten, writeError
}

func (writer *responseWriter) Flush() {
	if !writer.committed {
		writer.WriteHeader(http.StatusOK)
	}
	if httpFlusher, isFlusher := writer.ResponseWriter.(http.Flusher); isFlusher {
		httpFlusher.Flush()
	}
}

func (writer *responseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	httpHijacker, isHijacker := writer.ResponseWriter.(http.Hijacker)
	if !isHijacker {
		return nil, nil, errors.New("response writer does not support hijacking")
	}
	return httpHijacker.Hijack()
}

func (writer *responseWriter) Unwrap() http.ResponseWriter {
	return writer.ResponseWriter
}
