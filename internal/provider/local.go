package provider

import "github.com/lanesket/llm.log/internal/provider/wire"

// Local is the shared provider used for OpenAI-compatible chat requests sent
// to loopback hosts. The proxy selects it by host and path, not by domain.
// It is still registered so ByName("local") resolves stored records.
var Local Provider = &localProvider{}

func init() { Register(Local) }

type localProvider struct{}

func (l *localProvider) Name() string      { return "local" }
func (l *localProvider) Domains() []string { return nil }
func (l *localProvider) Formats() []wire.Format {
	return []wire.Format{wire.ChatCompletions}
}
