package service

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

var DigitalHumanOwnerInstance = uuid.NewString()

type dhExecutionLease interface {
	HeartbeatDigitalHumanJob(context.Context, string) error
	FenceDigitalHumanAttempt(context.Context, string, int, string, string) error
}

func dhHeartbeat(ctx context.Context, lease dhExecutionLease, id string) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			beat, stop := context.WithTimeout(ctx, 10*time.Second)
			err := lease.HeartbeatDigitalHumanJob(beat, id)
			stop()
			if err != nil && ctx.Err() == nil {
				slog.Warn("digital human heartbeat failed", "job_id", id)
			}
		}
	}
}
func dhPersist(write func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := write(ctx)
	if err != nil {
		slog.Error("digital human persistence failed", "error", err)
	}
	return err
}
func dhSubmissionRecorder(repo DigitalHumanVideoJobRepository, id string, index int, accepted *atomic.Bool) func(string, string, string) error {
	return func(provider, nativeID, stageKey string) error {
		accepted.Store(true)
		var lastErr error
		for attempt := 0; attempt < 2; attempt++ {
			lastErr = dhPersist(func(ctx context.Context) error {
				return repo.RecordDigitalHumanSubmission(ctx, id, index, provider, nativeID, stageKey)
			})
			if lastErr == nil {
				return nil
			}
			if attempt == 0 {
				time.Sleep(200 * time.Millisecond)
			}
		}
		return lastErr
	}
}

func (s *OpenAIGatewayService) executeDigitalHumanJob(repo DigitalHumanVideoJobRepository, dispatcher *DigitalHumanDispatcher, job DigitalHumanVideoJob, req DigitalHumanRequest, outputStageKey string, stagingKeys []string) {
	observe, finishObservation := observeDigitalHumanJob(repo, job.ID)
	defer finishObservation()
	req.onAttempt = observe
	if observe != nil {
		observe(DigitalHumanAttemptEvent{Phase: "preparing"})
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.digitalHumanExecuteTimeout(job.Seconds, job.InputKind, job.Model))
	var heartbeat sync.WaitGroup
	defer heartbeat.Wait() // Join after cancellation, before closing the observation queue.
	defer cancel()
	if lease, ok := repo.(dhExecutionLease); ok {
		heartbeat.Go(func() { dhHeartbeat(ctx, lease, job.ID) })
		req.beforeAttempt = func(ctx context.Context, provider, key string) error {
			return lease.FenceDigitalHumanAttempt(ctx, job.ID, -1, provider, key)
		}
	}
	if s.mediaCloud != nil {
		req.prepareInputs = s.mediaCloud.refreshDigitalHumanInputs
	}
	var accepted atomic.Bool
	var completed bool
	var stageMu sync.Mutex
	trackStage := func(key string) {
		if key == "" {
			return
		}
		stageMu.Lock()
		stagingKeys = append(stagingKeys, key)
		stageMu.Unlock()
	}
	defer func() {
		if s.mediaCloud != nil && (!accepted.Load() || completed) {
			stageMu.Lock()
			keys := append([]string(nil), stagingKeys...)
			stageMu.Unlock()
			clean, stop := context.WithTimeout(context.Background(), 20*time.Second)
			defer stop()
			s.mediaCloud.DeleteDigitalHumanStaging(clean, keys)
		}
	}()
	review := func(provider, nativeID, reason, code string, failure ...*DigitalHumanError) {
		message := "数字人任务待核实，费用仍在冻结中，请勿重复提交"
		if reason == "handoff_poll" {
			message = dhHandoffMessage
		}
		if job.IsSegmented {
			provider = "segmented"
			nativeID = ""
		}
		err := dhPersist(func(c context.Context) error {
			if len(failure) > 0 {
				c = withDHFailure(c, failure[0])
			}
			_, err := repo.ReviewDigitalHumanJob(c, job.ID, provider, nativeID, reason, code, message)
			return err
		})
		if err != nil {
			reason = "review_write_failed"
		}
		if reason == "handoff_poll" {
			return
		}
		s.notifyDigitalHumanReview(context.Background(), job, provider, nativeID, reason, code)
	}
	fail := func(err error) {
		var de *DigitalHumanError
		if !errors.As(err, &de) {
			de = &DigitalHumanError{Code: "digital_human_failed"}
		}
		if !de.RefundEligible && (accepted.Load() || de.UncertainPaidSubmission || de.ExternalJobID != "") {
			receipt := accepted.Load() || de.ExternalJobID != ""
			accepted.Store(true)
			reason := "dispatch_uncertain"
			if !job.IsSegmented && receipt && (ctx.Err() != nil || de.Code == "POLL_TIMEOUT" || de.Code == "MODAL_LOST") {
				reason = "handoff_poll"
			}
			review(de.Provider, de.ExternalJobID, reason, de.Code, de)
			return
		}
		if dhPersist(func(c context.Context) error {
			applied, e := repo.FailDigitalHumanJob(withDHFailure(c, de), job.ID, de.Provider, de.ExternalJobID, de.Code, digitalHumanFailureMessage(de.Code))
			if e == nil && !applied && job.IsSegmented {
				return errors.New("segment settlement preconditions not met")
			}
			if e == nil && applied {
				completed = true
				s.invalidateGoodPutWallet(c, job.EffectiveBillingUserID())
			}
			return e
		}) != nil {
			accepted.Store(true)
			review(de.Provider, de.ExternalJobID, "refund_write_failed", de.Code, de)
		}
	}
	if !s.MediaCloudArchiveEnabled() {
		fail(ErrMediaCloudUnavailable)
		return
	}
	threshold, _ := digitalHumanLongClipParams(s.cfg)
	segmented := !digitalHumanNativeLongClipModel(job.Model) && job.Seconds > min(60, threshold)
	if segmented {
		select {
		case dhScratchSlots <- struct{}{}:
			defer func() { <-dhScratchSlots }()
		default:
			fail(errors.New("digital human media capacity exhausted"))
			return
		}
	}
	dir, err := os.MkdirTemp("", "sub2-dh-seg-*")
	if err != nil {
		fail(err)
		return
	}
	defer func() { _ = os.RemoveAll(dir) }()
	master, duration, err := dhPrepareMaster(s, ctx, req, dir, job.Seconds)
	if err != nil {
		fail(err)
		return
	}
	var res *DigitalHumanResult
	if segmented {
		var extra []string
		res, outputStageKey, extra, err = s.executeSegmentedDigitalHumanJob(ctx, dispatcher, &job, req, repo, &accepted, dir, master, duration)
		stagingKeys = append(stagingKeys, extra...)
	} else {
		// Pin mutable remote audio to the exact samples that passed billing checks.
		if req.audioStageKey == "" {
			key, url, stageErr := s.stageLocalFileForDigitalHuman(ctx, job.UserID, job.ID, "audio", "audio/wav", master)
			if stageErr != nil {
				fail(stageErr)
				return
			}
			req.audioStageKey = key
			req.AudioURL = url
			trackStage(key)
		}
		req.onSubmission = dhSubmissionRecorder(repo, job.ID, -1, &accepted)
		if s.mediaCloud != nil {
			req.prepareOutputPut = func(pCtx context.Context, provider string, attempt int) (string, string, error) {
				keyOut, putOut, putErr := s.mediaCloud.PresignDigitalHumanAttemptOutputPut(pCtx, job.UserID, job.ID, provider, attempt)
				if putErr != nil || putOut == "" {
					return "", "", putErr
				}
				trackStage(keyOut)
				return keyOut, putOut, nil
			}
		}
		res, err = dispatcher.Dispatch(ctx, req)
		if err == nil && res != nil {
			outputStageKey = res.OutputStageKey
		}
	}
	if err != nil {
		fail(err)
		return
	}
	accepted.Store(true)
	if observe != nil {
		observe(DigitalHumanAttemptEvent{Phase: "archiving"})
	}
	key, err := s.archiveDigitalHumanResult(ctx, job, res, outputStageKey)
	if err != nil || key == "" {
		if !job.IsSegmented && ctx.Err() != nil && res.ExternalJobID != "" {
			review(res.Provider, res.ExternalJobID, "handoff_poll", "POLL_TIMEOUT")
		} else {
			review(res.Provider, res.ExternalJobID, "archive_failed", "archive_failed")
		}
		return
	}
	if job.IsSegmented && res.localFilm != "" {
		if err = dhPersist(func(c context.Context) error { return repo.RecordDigitalHumanStitch(c, job.ID, key) }); err != nil {
			review(res.Provider, "", "settlement_failed", "stitch_record_failed")
			return
		}
	}
	err = dhPersist(func(c context.Context) error {
		applied, e := repo.CompleteDigitalHumanJob(c, job.ID, res.Provider, res.ExternalJobID, key, res.BilledSec, res.EstimatedCostUSD)
		if applied && e == nil {
			s.invalidateGoodPutWallet(c, job.EffectiveBillingUserID())
			completed = true
		}
		return e
	})
	if err != nil {
		review(res.Provider, res.ExternalJobID, "settlement_failed", "settlement_failed")
	}
}
