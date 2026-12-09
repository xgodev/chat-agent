package proxy

import (
	"context"
	"net"
	"net/http"
	"time"

	"go.uber.org/fx"
)

// Options are where the agent reaches the proxy.
// @Config
type Options struct {
	URL    string `default:"http://127.0.0.1:8080/credentials" desc:"the bot's credential paths as the agent's git and kubectl reach them"`
	Egress string `default:"127.0.0.1:8089" desc:"the address the bot's egress proxy listens on, the agent's HTTPS_PROXY"`
}

// Provide provides the proxy of the agent's credentials and starts its egress proxy with the
// app.
// @Provide(index=0)
func Provide(lc fx.Lifecycle, o *Options, mint Minters, clusters Clusters) *Proxy {
	p := New(Config{URL: o.URL, EgressURL: "http://" + o.Egress, Mint: mint, Clusters: clusters, Hosts: Hosts})
	server := &http.Server{Handler: p.Egress(), ReadHeaderTimeout: dialTimeout}
	lc.Append(fx.Hook{
		OnStart: func(context.Context) error {
			listener, err := net.Listen("tcp", o.Egress)
			if err != nil {
				return err
			}
			go func() { _ = server.Serve(listener) }()
			return nil
		},
		OnStop: func(ctx context.Context) error {
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			return server.Shutdown(ctx)
		},
	})
	return p
}
