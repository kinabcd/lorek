package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// events streams bookshelf changes as server-sent events (spec §4.5):
//
//	event: series
//	data: {"id": "範例小說", "op": "update"}
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	ch, cancel := s.lib.Subscribe()
	defer cancel()
	other, cancelOther := s.hub.subscribe()
	defer cancelOther()

	fmt.Fprint(w, "retry: 3000\nevent: hello\ndata: {}\n\n")
	if err := rc.Flush(); err != nil {
		return
	}
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			data, _ := json.Marshal(ev)
			fmt.Fprintf(w, "event: series\ndata: %s\n\n", data)
		case ev := <-other:
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.name, ev.data)
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}
}
