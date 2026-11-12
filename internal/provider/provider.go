package provider

import "github.com/lanesket/llm.log/internal/provider/wire"

// Provider describes an API and its supported wire formats. Providers may be
// selected by registered host or dynamically by the proxy.
// Formats are listed most-specific first; the last one is the default fallback.
type Provider interface {
	Name() string
	Domains() []string
	Formats() []wire.Format
}

// ResolveFormat finds the matching format for a request path.
// Falls back to the provider's last (default) format.
func ResolveFormat(p Provider, path string) wire.Format {
	fmts := p.Formats()
	for _, f := range fmts {
		if f.MatchPath(path) {
			return f
		}
	}
	return fmts[len(fmts)-1]
}

var providers = map[string]Provider{}
var byName = map[string]Provider{}

func Register(p Provider) {
	byName[p.Name()] = p
	for _, d := range p.Domains() {
		providers[d] = p
	}
}

func Lookup(domain string) (Provider, bool) {
	p, ok := providers[domain]
	return p, ok
}

// ByName resolves a provider by its Name() — used when reading stored records,
// which persist the provider name rather than the request host.
func ByName(name string) (Provider, bool) {
	p, ok := byName[name]
	return p, ok
}
