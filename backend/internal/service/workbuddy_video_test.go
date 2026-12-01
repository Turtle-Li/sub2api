package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

const fixtureWorkBuddyOrigin = "https://video-relay.example"

func workBuddyFixtureAccount() Account {
	return Account{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"api_key": "workbuddy-video-test", "base_url": fixtureWorkBuddyOrigin + "/v1",
			"model_mapping": map[string]any{GoodPutH3Model: workBuddyH3NativeModel, KlingVideoModel: workBuddyKlingNativeModel}}}
}

func TestWorkBuddyVideoPreservesKlingFramesAndRejectsOtherInputs(t *testing.T) {
	parse := func(model, extra string) (*GoodPutVideoRequest, error) {
		body := []byte(fmt.Sprintf(`{"model":%q,"prompt":"calm lake",%s}`, model, extra))
		if model == KlingVideoModel {
			return ParseKlingVideoRequest("application/json", body)
		}
		return ParseGoodPutVideoRequest("application/json", body)
	}
	request, err := parse(KlingVideoModel, `"seconds":5,"size":"1280x720","input_reference":"data:image/jpeg;base64,AA==","media":[{"type":"last_frame","url":"https://asset.example/end.jpg"}]`)
	require.NoError(t, err)
	body, err := request.WorkBuddyVideoBody()
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"cn:kling-video-v3","prompt":"calm lake","seconds":5,"resolution":"720P","image":"data:image/jpeg;base64,AA==","last_image":"https://asset.example/end.jpg","enable_audio":true,"watermark":true,"wait":false}`, string(body))
	for _, bad := range []string{
		`"seconds":5,"media":[{"type":"last_frame","url":"https://asset.example/end.jpg"}]`,
		`"seconds":5,"media":[{"type":"reference_audio","url":"https://asset.example/audio.mp3"}]`,
		`"seconds":5,"input_reference":"http://asset.example/in.jpg"`,
		`"seconds":5,"seed":0`,
		`"seconds":5,"size":"1536x672"`,
	} {
		_, err := parse(KlingVideoModel, bad)
		require.Error(t, err, bad)
	}
	for _, tc := range []struct{ model, fields string }{
		{GoodPutH3Model, `"seconds":5,"size":"1536x672"`},
		{GoodPutH3Model, `"seconds":5,"media":[{"type":"reference_image","url":"https://asset.example/ref.jpg"}]`},
		{GoodPutH3FastModel, `"seconds":5,"size":"1344x768"`},
	} {
		request, err := parse(tc.model, tc.fields)
		require.NoError(t, err, "legacy GoodPut request must remain supported")
		_, err = request.WorkBuddyVideoBody()
		require.Error(t, err, "must not silently degrade request on the preferred route")
	}
}

func TestWorkBuddyVideoAccountCannotServeTextOrSeedance(t *testing.T) {
	a := workBuddyFixtureAccount()
	require.True(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityWorkBuddyVideo))
	for _, cap := range []OpenAIEndpointCapability{"", OpenAIEndpointCapabilityChatCompletions, OpenAIEndpointCapabilityResponses, OpenAIEndpointCapabilityEmbeddings,
		OpenAIEndpointCapabilityGoodPutVideo, OpenAIEndpointCapabilitySeedance, OpenAIEndpointCapabilityHiAPIVideo, OpenAIEndpointCapabilityMuseVideo} {
		require.False(t, a.SupportsOpenAIEndpointCapability(cap), cap)
	}
	mapping, ok := a.Credentials["model_mapping"].(map[string]any)
	require.True(t, ok)
	mapping["other-model"] = "other-model"
	require.False(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityWorkBuddyVideo))
	require.False(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityChatCompletions))
}

type workBuddyWorkerFixture struct {
	UsageBillingBatchRepository
	WorkBuddyVideoJobRepository
	job           *DurableVideoJob
	state, reason string
	billed        int
}

func (r *workBuddyWorkerFixture) WorkBuddyVideoJobs() WorkBuddyVideoJobRepository { return r }
func (r *workBuddyWorkerFixture) ClaimVideoJob(context.Context) (*DurableVideoJob, error) {
	if r.state != "" {
		return nil, nil
	}
	return r.job, nil
}
func (r *workBuddyWorkerFixture) FinishVideoJob(_ context.Context, _, state string) (bool, error) {
	r.state = state
	return true, nil
}
func (r *workBuddyWorkerFixture) ReviewWorkBuddyVideoJob(_ context.Context, _, reason string) (bool, error) {
	r.state, r.reason = "review", reason
	return true, nil
}
func (r *workBuddyWorkerFixture) CompleteWorkBuddyVideoJob(_ context.Context, _ string, seconds int) (bool, error) {
	r.state, r.billed = "completed", seconds
	return true, nil
}

type workBuddyReconcileTransport struct {
	HTTPUpstream
	call func(*http.Request, int64) (*http.Response, error)
}

func (u workBuddyReconcileTransport) Do(req *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	return u.call(req, accountID)
}

func TestWorkBuddyVideoReconcileVerifiedCompletionWithoutReads(t *testing.T) {
	for _, tc := range []struct {
		name, model, state, origin, native, output, wantState string
		meter, billed                                         int
		mustNotConnect                                        bool
	}{
		{name: "Kling rounds upstream but not wallet", model: KlingVideoModel, state: "completed", meter: 6, billed: 5, wantState: "completed"},
		{name: "H3 settles actual within quote", model: GoodPutH3Model, state: "completed", meter: 4, billed: 4, wantState: "completed"},
		{name: "H3 over quote holds for review", model: GoodPutH3Model, state: "completed", meter: 6, wantState: "review"},
		{name: "bound failure refunds", model: GoodPutH3Model, state: "failed", wantState: "failed"},
		{name: "no result not a charge", model: KlingVideoModel, state: "completed", meter: 6, output: `[]`},
		{name: "mismatched receipt stays pending", model: KlingVideoModel, state: "completed", meter: 6, native: "42-WandVideo-other"},
		{name: "original relay cannot be replaced", model: GoodPutH3Model, origin: "https://different-relay.example", mustNotConnect: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := workBuddyFixtureAccount()
			job := &DurableVideoJob{ID: "test-reserve", NativeID: "42-WandVideo-abc", Model: tc.model,
				APIKeyID: 20, AccountID: a.ID, Seconds: 5, CreatedAt: time.Now(), RelayOrigin: fixtureWorkBuddyOrigin}
			if tc.origin != "" {
				job.RelayOrigin = tc.origin
			}
			fixture := &workBuddyWorkerFixture{job: job}
			lanes := NewUsageBillingLaneCombiner(fixture)
			t.Cleanup(lanes.Stop)
			var calls int
			s := &OpenAIGatewayService{cfg: &config.Config{Gateway: config.GatewayConfig{WorkBuddyVideoBaseURL: fixtureWorkBuddyOrigin}},
				usageBillingRepo: lanes, accountRepo: &openAIRecordUsageAccountRepoStub{account: &a},
				concurrencyService: NewConcurrencyService(stubConcurrencyCache{}),
				httpUpstream: workBuddyReconcileTransport{call: func(req *http.Request, accountID int64) (*http.Response, error) {
					calls++
					require.Equal(t, a.ID, accountID)
					require.Equal(t, http.MethodGet, req.Method)
					require.Equal(t, fixtureWorkBuddyOrigin+"/v1/videos/"+job.NativeID, req.URL.String())
					require.True(t, HTTPUpstreamRedirectsDisabled(req.Context()))
					out, native := tc.output, tc.native
					if out == "" {
						out = `[{"url":"https://storage.example/clip.mp4?sig=private"}]`
					}
					if native == "" {
						native = job.NativeID
					}
					wire := fmt.Sprintf(`{"id":%q,"status":%q,"data":%s,"usage":{"output_video_duration":%d,"credit":82.14}}`, native, tc.state, out, tc.meter)
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(wire))}, nil
				}},
			}
			s.reconcileWorkBuddyVideo(t.Context())
			if tc.mustNotConnect {
				require.Zero(t, calls)
			} else {
				require.Equal(t, 1, calls)
			}
			require.Equal(t, tc.wantState, fixture.state)
			require.Equal(t, tc.billed, fixture.billed)
		})
	}
}
