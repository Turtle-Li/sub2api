package service

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"go.uber.org/zap"
)

const imageUpscaleCloudMaxQueue = 8

type upscaleSourceRequest struct {
	scale    int
	tier     string
	owned    bool
	shanghai *shanghaiUpscaleAttempt
}

func (r *upscaleSourceRequest) prepare(source []byte) (width, height int, bypass *ImageUpscaleResult, err error) {
	if len(source) > imageUpscaleMaxSourceBytes {
		return 0, 0, nil, imageUpscaleError("SOURCE_LIMIT_EXCEEDED", 0, false, nil)
	}
	if r.tier != "" {
		w, h, mime, err := decodeUpscaleImageConfig(source)
		if err != nil {
			return 0, 0, nil, imageUpscaleError("INVALID_SOURCE_IMAGE", 0, false, err)
		}
		var needed bool
		r.scale, needed = imageUpscaleScaleForDimensions(r.tier, w, h)
		if !needed {
			r.owned = false
			return w, h, &ImageUpscaleResult{Data: source, MimeType: mime, Width: w, Height: h, Scale: 1}, nil
		}
	}
	width, height, _, err = validateUpscaleSource(source)
	return width, height, nil, err
}

// Keep the shared Mini admission limit ahead of potentially large source loads.
// On overflow the independent cloud slot covers both the load and the cloud call.
func (s *ImageUpscaleService) routeUpscale(ctx context.Context, class imageUpscaleWorkClass, req upscaleSourceRequest, load func(context.Context) ([]byte, error)) (*ImageUpscaleResult, error) {
	if !s.Active() {
		return nil, imageUpscaleError("UNAVAILABLE", 0, false, nil)
	}
	if _, tierOK := RequestedImageUpscaleScale(req.tier); !tierOK && req.scale != 2 && req.scale != 4 {
		return nil, imageUpscaleError("INVALID_SCALE", 0, false, nil)
	}
	if load == nil {
		return nil, imageUpscaleError("INVALID_SOURCE_IMAGE", 0, false, nil)
	}
	job, cancelJob := imageUpscaleLifecycleContext(ctx, s.cfg)
	defer cancelJob()
	if job.Err() != nil {
		return nil, imageUpscaleError("JOB_TIMEOUT", 0, true, job.Err())
	}
	if s.colabUpscale != nil {
		return s.routeUpscaleWithColab(job, class, req, load)
	}
	startedAt := time.Now()
	var trace []string
	mini := job
	if s.cloudUpscale != nil {
		deadline, _ := job.Deadline()
		reserve := min(time.Until(deadline)/3, 3*time.Minute)
		var cancel context.CancelFunc
		mini, cancel = context.WithDeadline(job, deadline.Add(-reserve))
		defer cancel()
	}
	// A short burst inside the configured queue is not a reason to spend money.
	miniErr := s.acquireClass(mini, class)
	hasMini := miniErr == nil
	defer func() {
		if hasMini {
			s.release()
		}
	}()
	if !hasMini {
		trace = append(trace, "mini:"+upscaleFailureCode(miniErr))
		if req.shanghai != nil && req.shanghai.state.MiniExpires != nil && !req.shanghai.state.MiniFailed {
			s.recordUpscaleDispatch(startedAt, class, req.scale, 0, 0, nil, miniErr, trace, "none", "", false)
			return nil, miniErr
		}
		if err := s.acquireCloud(job, miniErr); err != nil {
			trace = append(trace, "aliyun:"+upscaleFailureCode(err))
			s.recordUpscaleDispatch(startedAt, class, req.scale, 0, 0, nil, err, trace, "none", "", true)
			return nil, err
		}
		defer func() { <-s.cloudSlots }()
	}
	source, err := load(job)
	if err != nil {
		s.recordUpscaleDispatch(startedAt, class, req.scale, 0, 0, nil, err, trace, "none", "", !hasMini)
		return nil, err
	}
	defer func() {
		if req.owned {
			clearBytes(source)
		}
	}()
	width, height, bypass, err := req.prepare(source)
	if err != nil || bypass != nil {
		if err != nil {
			s.recordUpscaleDispatch(startedAt, class, req.scale, width, height, nil, err, trace, "none", "", false)
		}
		return bypass, err
	}
	if hasMini {
		var result *ImageUpscaleResult
		if req.shanghai != nil {
			result, err = s.runShanghaiMini(mini, req.shanghai, source, width, height, req.scale)
		} else {
			result, err = s.runMiniUpscale(mini, source, width, height, req.scale)
		}
		if err == nil {
			trace = append(trace, "mini:ok")
			s.recordUpscaleDispatch(startedAt, class, req.scale, width, height, result, nil, trace, "mini", "mini_direct", false)
			return result, nil
		}
		trace = append(trace, "mini:"+upscaleFailureCode(err))
		var deliveryFailure *batchImageDeliveryFailure
		if req.shanghai != nil && errors.As(err, &deliveryFailure) {
			s.recordUpscaleDispatch(startedAt, class, req.scale, width, height, nil, err, trace, "none", "", false)
			return nil, err
		}
		miniErr = err
		// Hold Mini admission until cloud admission succeeds: waiting failovers must
		// not accumulate decoded full-size sources outside both memory budgets.
		if err = s.acquireCloud(job, miniErr); err != nil {
			trace = append(trace, "aliyun:"+upscaleFailureCode(err))
			s.recordUpscaleDispatch(startedAt, class, req.scale, width, height, nil, err, trace, "none", "", true)
			return nil, err
		}
		defer func() { <-s.cloudSlots }()
		s.release()
		hasMini = false
	}
	result, err := s.runAliyunFallback(job, req, source, miniErr)
	if err == nil {
		trace = append(trace, "aliyun:ok")
		s.recordUpscaleDispatch(startedAt, class, req.scale, width, height, result, nil, trace, "aliyun", "dual_fail_to_aliyun", true)
		return result, nil
	}
	trace = append(trace, "aliyun:"+upscaleFailureCode(err))
	s.recordUpscaleDispatch(startedAt, class, req.scale, width, height, nil, err, trace, "none", "", true)
	return nil, err
}

func (s *ImageUpscaleService) recordUpscaleDispatch(
	startedAt time.Time,
	class imageUpscaleWorkClass,
	scale, srcW, srcH int,
	res *ImageUpscaleResult,
	err error,
	trace []string,
	finalLayer, routeKey string,
	fallback bool,
) {
	if s == nil || s.metrics == nil {
		return
	}
	ev := UpscaleDispatchEvent{
		Timestamp:    time.Now().UTC(),
		WorkClass:    upscaleWorkClassName(class),
		Scale:        scale,
		SourceWidth:  srcW,
		SourceHeight: srcH,
		RouteTrace:   trace,
		FinalLayer:   finalLayer,
		Fallback:     fallback,
		TotalMs:      time.Since(startedAt).Milliseconds(),
	}
	if res != nil {
		ev.TargetWidth = res.Width
		ev.TargetHeight = res.Height
		if ev.Scale == 0 {
			ev.Scale = res.Scale
		}
	}
	if err == nil {
		ev.Status = "ok"
	} else {
		ev.ErrorCode = upscaleFailureCode(err)
		if isUpscaleClientError(err) {
			ev.Status = "client_error"
		} else {
			ev.Status = "error"
		}
	}
	s.metrics.RecordEvent(ev, routeKey)
}

func (s *ImageUpscaleService) routeUpscaleWithColab(job context.Context, class imageUpscaleWorkClass, req upscaleSourceRequest, load func(context.Context) ([]byte, error)) (*ImageUpscaleResult, error) {
	startedAt := time.Now()
	var trace []string
	deadline, _ := job.Deadline()
	reserve := min(time.Until(deadline)/3, 3*time.Minute)
	mini, cancelMini := context.WithDeadline(job, deadline.Add(-reserve))
	defer cancelMini()

	var source []byte
	var width, height int
	var sourceAdmitted bool
	var bypassed bool
	defer func() {
		if req.owned {
			clearBytes(source)
		}
		if sourceAdmitted {
			<-s.failoverSourceSlots
		}
	}()
	// Source admission survives provider handoffs. It is never waited on while
	// holding a provider slot, so admitted sources can always make progress.
	withSource := func(run func() (*ImageUpscaleResult, error)) (result *ImageUpscaleResult, err error, terminal bool) {
		if err := job.Err(); err != nil {
			return nil, imageUpscaleError("JOB_TIMEOUT", 0, true, err), true
		}
		if !sourceAdmitted {
			select {
			case s.failoverSourceSlots <- struct{}{}:
				sourceAdmitted = true
			default:
				return nil, imageUpscaleError("BACKPRESSURE", http.StatusTooManyRequests, true, nil), true
			}
			source, err = load(job)
			if err != nil {
				return nil, err, true
			}
			width, height, result, err = req.prepare(source)
			if err != nil || result != nil {
				if result != nil && err == nil {
					bypassed = true
				}
				return result, err, true
			}
		}
		result, err = run()
		return result, err, err == nil
	}
	runColab := func(ctx context.Context) (*ImageUpscaleResult, error, bool) {
		if err := s.acquireColab(ctx); err != nil {
			trace = append(trace, "colab:"+upscaleFailureCode(err))
			return nil, err, false
		}
		defer func() { <-s.colabSlots }()
		result, err, terminal := withSource(func() (*ImageUpscaleResult, error) {
			if a := req.shanghai; a != nil {
				state, err := a.slot.status(ctx)
				if err != nil {
					return nil, err
				}
				if state.Image != nil {
					if state.Image.Width != width*req.scale || state.Image.Height != height*req.scale {
						return nil, batchImageDeliveryError("shanghai_mini", "SHANGHAI_MINI_DIMENSIONS_INVALID", nil)
					}
					return shanghaiImageResult(state.Image), nil
				}
				if state.CloudClaimed || (state.MiniExpires != nil && !state.MiniFailed) {
					return nil, batchImageDeliveryError("shanghai", "SHANGHAI_FALLBACK_CLAIM_UNCONFIRMED", nil)
				}
				// A prepared Shanghai slot only accepts fallback bytes after a
				// /cloud claim. The Aliyun gate alone owns that claim.
				if state.MiniExpires != nil {
					return nil, imageUpscaleError("COLAB_SHANGHAI_SLOT_PREPARED", 0, false, nil)
				}
			}
			if s.isColabCircuitOpen() {
				return nil, imageUpscaleError("COLAB_COOLDOWN", 0, true, nil)
			}
			result, err := s.colabUpscale(ctx, source, width, height, req.scale)
			s.recordColabResult(err)
			if err != nil {
				logger.L().Warn("image_upscale.colab_failed", zap.String("colab_code", upscaleFailureCode(err)), zap.Int("scale", req.scale))
			}
			return result, err
		})
		if !bypassed {
			if err == nil {
				trace = append(trace, "colab:ok")
			} else {
				trace = append(trace, "colab:"+upscaleFailureCode(err))
			}
		}
		var rejected *ImageUpscaleError
		var deliveryFailure *batchImageDeliveryFailure
		return result, err, terminal || (errors.As(err, &rejected) && rejected.Code == "COLAB_REJECTED") || errors.As(err, &deliveryFailure)
	}
	runMini := func(granted bool) (*ImageUpscaleResult, error, bool) {
		if !granted {
			if err := s.acquireClass(mini, class); err != nil {
				trace = append(trace, "mini:"+upscaleFailureCode(err))
				a := req.shanghai
				return nil, err, a != nil && a.state.MiniExpires != nil && !a.state.MiniFailed
			}
		}
		defer s.release()
		result, err, terminal := withSource(func() (*ImageUpscaleResult, error) {
			if req.shanghai != nil {
				return s.runShanghaiMini(mini, req.shanghai, source, width, height, req.scale)
			}
			return s.runMiniUpscale(mini, source, width, height, req.scale)
		})
		if !bypassed {
			if err == nil {
				trace = append(trace, "mini:ok")
			} else {
				trace = append(trace, "mini:"+upscaleFailureCode(err))
			}
		}
		var deliveryFailure *batchImageDeliveryFailure
		return result, err, terminal || (req.shanghai != nil && errors.As(err, &deliveryFailure))
	}

	preferredBatch := class == imageUpscaleWorkBatch && req.shanghai == nil && s.cfg.ColabPreferForBatch
	fastMini := preferredBatch && s.tryAcquireMiniSlot(class)
	colabFirst := preferredBatch && !fastMini
	if colabFirst {
		// Leave a normal Mini queue window even if the Colab queue or POST stalls.
		miniDeadline, _ := mini.Deadline()
		first, cancel := context.WithTimeout(job, time.Until(miniDeadline)/2)
		result, err, terminal := runColab(first)
		cancel()
		if terminal {
			if !bypassed {
				layer, routeKey := "none", ""
				if err == nil {
					layer, routeKey = "colab", "colab_batch_overflow"
				}
				s.recordUpscaleDispatch(startedAt, class, req.scale, width, height, result, err, trace, layer, routeKey, false)
			}
			return result, err
		}
	}
	result, miniErr, terminal := runMini(fastMini)
	if terminal {
		if !bypassed {
			layer, routeKey := "none", ""
			if miniErr == nil {
				layer = "mini"
				if colabFirst {
					routeKey = "colab_fallback_to_mini"
				} else {
					routeKey = "mini_direct"
				}
			}
			s.recordUpscaleDispatch(startedAt, class, req.scale, width, height, result, miniErr, trace, layer, routeKey, colabFirst)
		}
		return result, miniErr
	}
	if !colabFirst && (req.shanghai == nil || req.shanghai.state.MiniExpires == nil) {
		colab := job
		if s.cloudUpscale != nil {
			var cancel context.CancelFunc
			colab, cancel = context.WithTimeout(job, time.Until(deadline)/2)
			defer cancel()
		}
		if result, err, terminal := runColab(colab); terminal {
			if !bypassed {
				layer, routeKey := "none", ""
				if err == nil {
					layer, routeKey = "colab", "mini_fallback_to_colab"
				}
				s.recordUpscaleDispatch(startedAt, class, req.scale, width, height, result, err, trace, layer, routeKey, true)
			}
			return result, err
		}
	}
	if err := s.acquireCloud(job, miniErr); err != nil {
		trace = append(trace, "aliyun:"+upscaleFailureCode(err))
		s.recordUpscaleDispatch(startedAt, class, req.scale, width, height, nil, err, trace, "none", "", true)
		return nil, err
	}
	defer func() { <-s.cloudSlots }()
	result, err, _ := withSource(func() (*ImageUpscaleResult, error) {
		return s.runAliyunFallback(job, req, source, miniErr)
	})
	if !bypassed {
		if err == nil {
			trace = append(trace, "aliyun:ok")
			s.recordUpscaleDispatch(startedAt, class, req.scale, width, height, result, nil, trace, "aliyun", "dual_fail_to_aliyun", true)
		} else {
			trace = append(trace, "aliyun:"+upscaleFailureCode(err))
			s.recordUpscaleDispatch(startedAt, class, req.scale, width, height, nil, err, trace, "none", "", true)
		}
	}
	return result, err
}

func (s *ImageUpscaleService) runAliyunFallback(job context.Context, req upscaleSourceRequest, source []byte, miniErr error) (*ImageUpscaleResult, error) {
	if job.Err() != nil {
		return nil, imageUpscaleError("JOB_TIMEOUT", 0, true, job.Err())
	}
	reason := upscaleFailureCode(miniErr)
	logger.L().Info("image_upscale.aliyun_fallback", zap.String("mini_code", reason), zap.Int("scale", req.scale))
	var beforePaid func() error
	var winner *ImageUpscaleResult
	if a := req.shanghai; a != nil {
		beforePaid = func() error {
			return a.withWrite(job, 5*time.Second, func(gateCtx context.Context) error {
				result, err := a.slot.claimCloud(gateCtx)
				winner = result
				if err == nil && winner != nil {
					return errShanghaiMiniWon
				}
				return err
			})
		}
	}
	result, err := s.cloudUpscale(job, source, req.scale, beforePaid)
	if errors.Is(err, errShanghaiMiniWon) && winner != nil {
		return winner, nil
	}
	if err != nil {
		logger.L().Warn("image_upscale.aliyun_fallback_failed", zap.String("mini_code", reason), zap.String("cloud_code", upscaleFailureCode(err)), zap.Int("scale", req.scale))
		return nil, err
	}
	return result, nil
}

func (s *ImageUpscaleService) acquireCloud(ctx context.Context, miniErr error) error {
	if s.cloudUpscale == nil {
		return miniErr
	}
	PreventAsyncImageTaskReplay(ctx) // Cloud admission must not replay an already generated source, either.
	if ctx.Err() != nil {
		return imageUpscaleError("JOB_TIMEOUT", 0, true, ctx.Err())
	}
	select {
	case s.cloudSlots <- struct{}{}:
		return nil
	default:
	}
	waiting := s.cloudWaiting.Add(1)
	defer s.cloudWaiting.Add(-1)
	if waiting > imageUpscaleCloudMaxQueue {
		return imageUpscaleError("ALIYUN_BACKPRESSURE", http.StatusServiceUnavailable, true, nil)
	}
	select {
	case s.cloudSlots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return imageUpscaleError("JOB_TIMEOUT", 0, true, ctx.Err())
	}
}

func upscaleFailureCode(err error) string {
	var e *ImageUpscaleError
	if errors.As(err, &e) {
		return e.Code
	}
	return "UNAVAILABLE"
}
