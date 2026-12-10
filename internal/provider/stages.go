package provider

import (
	"context"
	"net/http/httptrace"
	"sync"
	"time"

	"github.com/erdajt/wraith/internal/ollama"
)

// staged says what a request is waiting for until its first piece arrives: once the request is written the
// service has it, and a local server is either loading the model or reading the prompt. nothing is said after
// the first piece, and settled waits for the watcher, so no stage arrives once the call has returned.
func (c *Client) staged(ctx context.Context, model string, emit func(ollama.Response)) (context.Context, func(ollama.Response), func()) {
	if emit == nil {
		return ctx, nil, func() {}
	}
	var said sync.Mutex
	answered := false
	stage := func(text string) {
		said.Lock()
		defer said.Unlock()
		if !answered {
			emit(ollama.Response{Stage: text})
		}
	}
	watch, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	var once sync.Once
	local := c.Profile.Kind == "ollama" && c.Client != nil
	written := func(httptrace.WroteRequestInfo) {
		once.Do(func() {
			if !local {
				stage("waiting for the model")
				close(done)
				return
			}
			go func() {
				defer close(done)
				for {
					asked, cancel := context.WithTimeout(watch, time.Second)
					loaded := c.Client.Loaded(asked, model)
					cancel()
					if watch.Err() != nil {
						return
					}
					if loaded {
						stage("reading the prompt")
					} else {
						stage("loading the model")
					}
					select {
					case <-watch.Done():
						return
					case <-time.After(time.Second):
					}
				}
			}()
		})
	}
	through := func(chunk ollama.Response) {
		said.Lock()
		defer said.Unlock()
		if !answered {
			answered = true
			stop()
		}
		emit(chunk)
	}
	settled := func() {
		stop()
		once.Do(func() { close(done) })
		<-done
	}
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{WroteRequest: written}), through, settled
}
