package service

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
)

const modelQualityMaxConcurrent = 8

var ErrModelQualityBusy = errors.New("已有进行中的检测，或后台任务已满")

// Submit 只在记录写入成功后接收任务；网页断开不会取消已接收的生成。
func (s *ModelQualityService) Submit(ctx context.Context, run *ModelQualityRun, generate func(context.Context, string, func(string) error) error) error {
	s.mu.Lock()
	if _, exists := s.active[run.UserID]; exists || len(s.active) >= modelQualityMaxConcurrent || s.ctx.Err() != nil {
		s.mu.Unlock()
		return ErrModelQualityBusy
	}
	s.active[run.UserID] = struct{}{}
	s.wg.Add(1)
	s.mu.Unlock()
	release := func() {
		s.mu.Lock()
		delete(s.active, run.UserID)
		s.mu.Unlock()
		s.wg.Done()
	}
	run.Status, run.Background, run.RequestID = "running", true, uuid.NewString()
	if err := s.repo.Create(ctx, run); err != nil {
		release()
		return err
	}
	go func(job ModelQualityRun) {
		defer release()
		s.generate(job, generate)
	}(*run)
	return nil
}

func (s *ModelQualityService) Stop() {
	if s == nil || s.cancel == nil {
		return
	}
	s.mu.Lock()
	s.cancel()
	s.mu.Unlock()
	s.wg.Wait()
}

func (s *ModelQualityService) generate(run ModelQualityRun, generate func(context.Context, string, func(string) error) error) {
	ctx, cancel := context.WithTimeout(s.ctx, 8*time.Minute)
	defer cancel()
	var output strings.Builder
	status, content, message := "failed", "", "后台检测异常中断，请重新发起"
	defer func() {
		if recover() != nil {
			slog.Error("模型智检后台任务异常", "run_id", run.ID)
		}
		// 失败时保留已收到的部分回答，但不能把空格占位保存为回答。
		if status == "failed" {
			content = modelQualityPreview(run.Theme, output.String())
		}
		// 超时、关机时生成上下文已经取消，终态仍要单独落库。
		finalCtx, finalCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer finalCancel()
		if err := s.repo.UpdateBackground(finalCtx, run.ID, run.UserID, status, content, message); err != nil {
			slog.Warn("模型智检终态保存失败", "run_id", run.ID)
		}
	}()
	var nextSave time.Time
	err := generate(ctx, run.RequestID, func(delta string) error {
		if len(delta) > ModelQualityMaxOutput-output.Len() {
			return ModelQualityFailure("模型输出超过智检记录大小限制")
		}
		output.WriteString(delta)
		if strings.TrimSpace(delta) != "" && !time.Now().Before(nextSave) {
			nextSave = time.Now().Add(time.Second)
			// 进度更新失败不能取消可能已经计费的模型生成；终态会再次写入。
			progressCtx, cancelProgress := context.WithTimeout(ctx, time.Second)
			err := s.repo.UpdateBackground(progressCtx, run.ID, run.UserID, "running", modelQualityPreview(run.Theme, output.String()), "")
			cancelProgress()
			if err != nil && ctx.Err() == nil {
				slog.Warn("模型智检进度保存失败", "run_id", run.ID)
			}
		}
		return nil
	})
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		message = "后台检测超过 8 分钟，未获得完整结果"
	case ctx.Err() != nil:
		message = "服务停止，后台检测已中断；未自动重试"
	case err != nil:
		var failure ModelQualityFailure
		if errors.As(err, &failure) {
			message = string(failure)
		}
	default:
		result, err := ModelQualityOutput(run.Theme, output.String())
		if err != nil {
			message = err.Error()
			return
		}
		status, content, message = "completed", result, ""
	}
}

func modelQualityPreview(theme, output string) string {
	if theme == "pelican" || theme == "custom" {
		return extractModelQualityHTML(output)
	}
	return strings.TrimSpace(output)
}

// ModelQualityFailure 仅用于程序固定生成的公开说明，不传递上游原始错误。
type ModelQualityFailure string

func (e ModelQualityFailure) Error() string { return string(e) }
