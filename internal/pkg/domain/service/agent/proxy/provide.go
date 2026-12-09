package proxy

import "time"

// Options are where the agent reaches the proxy.
// @Config
type Options struct {
	URL string `default:"http://127.0.0.1:8080/credentials" desc:"the bot's credential proxy as the agent's git, gcloud and kubectl reach it"`
}

// Provide provides the proxy of the agent's git hosts and Google Cloud.
// @Provide(index=0)
func Provide(o *Options, mint Minter) *Proxy {
	return New(o.URL, mint, time.Now, Hosts...)
}
