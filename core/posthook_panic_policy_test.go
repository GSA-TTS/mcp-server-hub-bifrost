package bifrost

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/maximhq/bifrost/core/schemas"
	"github.com/stretchr/testify/require"
)

type cg28FailingPostHook struct {
	fakeRoutingPlugin
	panicHook bool
}

func (p *cg28FailingPostHook) PostLLMHook(_ *schemas.BifrostContext, resp *schemas.BifrostResponse, err *schemas.BifrostError) (*schemas.BifrostResponse, *schemas.BifrostError, error) {
	if p.panicHook {
		panic("cg28-synthetic-private-panic")
	}
	return resp, err, errors.New("cg28 ordinary plugin error")
}

func TestCG28PostHookPanicPolicy(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, optedIn := range []bool{false, true} {
			for _, panicHook := range []bool{false, true} {
				t.Run(fmt.Sprintf("stream=%t/opt-in=%t/panic=%t", stream, optedIn, panicHook), func(t *testing.T) {
					outer := &recordingPostHookPlugin{fakeRoutingPlugin: fakeRoutingPlugin{name: "outer"}}
					bad := &cg28FailingPostHook{fakeRoutingPlugin: fakeRoutingPlugin{name: "bad"}, panicHook: panicHook}
					pipeline := &PluginPipeline{llmPlugins: []schemas.LLMPlugin{outer, bad},
						logger: NewDefaultLogger(schemas.LogLevelError), tracer: &schemas.NoOpTracer{}}
					ctx := schemas.NewBifrostContext(context.Background(), schemas.NoDeadline)
					t.Cleanup(ctx.Cancel)
					ctx.SetValue(schemas.BifrostContextKeyFailClosedPostHookPanic, optedIn)
					if stream {
						ctx.SetValue(schemas.BifrostContextKeyStreamStartTime, time.Now())
					}
					in := &schemas.BifrostResponse{}
					var out *schemas.BifrostResponse
					var err *schemas.BifrostError
					require.NotPanics(t, func() { out, err = pipeline.RunPostLLMHooks(ctx, in, nil, 2) })
					if optedIn && panicHook {
						require.Nil(t, out)
						require.NotNil(t, err)
						require.Equal(t, "LLM gateway inference failed", err.Error.Message)
						require.NotContains(t, err.Error.Message, "synthetic-private")
						require.False(t, outer.ran, "later hooks cannot restore success")
					} else {
						require.Same(t, in, out)
						require.Nil(t, err)
						require.True(t, outer.ran)
					}
					require.Len(t, pipeline.postHookErrors, 1)
				})
			}
		}
	}
}
