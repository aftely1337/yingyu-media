package mediaimport

import (
	"context"
	"encoding/base64"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nianzhibai/91/backend/internal/onlinesource"
)

type onlineHLSRelay struct {
	manifestURL string
	relay       *onlinesource.Relay
	session     *onlinesource.Session
	server      *http.Server
	done        chan struct{}
	stopContext func() bool
	closeOnce   sync.Once
}

type onlineHLSReadyListener struct {
	net.Listener
	ready     chan struct{}
	readyOnce sync.Once
}

func (l *onlineHLSReadyListener) Accept() (net.Conn, error) {
	l.readyOnce.Do(func() { close(l.ready) })
	return l.Listener.Accept()
}

func startOnlineHLSRelay(
	ctx context.Context,
	sourceID string,
	result onlinesource.PlayResult,
) (*onlineHLSRelay, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	sessions := onlinesource.NewSessionStore()
	session, err := sessions.Put(sourceID, result)
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}

	relay := onlinesource.NewRelay(sessions)
	server := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			serveOnlineHLSRelay(w, req, relay, session)
		}),
	}
	readyListener := &onlineHLSReadyListener{
		Listener: listener,
		ready:    make(chan struct{}),
	}
	onlineRelay := &onlineHLSRelay{
		manifestURL: "http://" + listener.Addr().String() + relay.ManifestURL(session),
		relay:       relay,
		session:     session,
		server:      server,
		done:        make(chan struct{}),
	}
	go func() {
		defer close(onlineRelay.done)
		_ = server.Serve(readyListener)
	}()
	<-readyListener.ready
	onlineRelay.stopContext = context.AfterFunc(ctx, func() {
		_ = server.Close()
	})
	if err := ctx.Err(); err != nil {
		onlineRelay.close()
		return nil, err
	}
	return onlineRelay, nil
}

func (r *onlineHLSRelay) close() {
	if r == nil {
		return
	}
	r.closeOnce.Do(func() {
		if r.stopContext != nil {
			r.stopContext()
		}
		_ = r.server.Close()
	})
	<-r.done
}

func serveOnlineHLSRelay(
	w http.ResponseWriter,
	req *http.Request,
	relay *onlinesource.Relay,
	expected *onlinesource.Session,
) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	parts := strings.Split(strings.TrimPrefix(req.URL.Path, "/"), "/")
	if len(parts) != 4 || parts[0] != "p" || parts[1] != "source" {
		http.NotFound(w, req)
		return
	}
	if req.URL.Query().Get("session") != expected.ID || parts[2] != expected.SourceID {
		http.NotFound(w, req)
		return
	}

	writer := http.ResponseWriter(w)
	if req.Method == http.MethodHead {
		writer = onlineHLSHeadResponseWriter{ResponseWriter: w}
	}
	switch parts[3] {
	case "manifest":
		relay.ServeManifest(writer, req, expected)
	case "segment", "key", "direct":
		target, err := base64.RawURLEncoding.DecodeString(req.URL.Query().Get("u"))
		if err != nil {
			target = nil
		}
		relay.ServeMedia(
			writer,
			req,
			expected,
			string(target),
			req.URL.Query().Get("s"),
		)
	default:
		http.NotFound(w, req)
	}
}

type onlineHLSHeadResponseWriter struct {
	http.ResponseWriter
}

func (w onlineHLSHeadResponseWriter) Write(body []byte) (int, error) {
	return len(body), nil
}
