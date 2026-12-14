package service

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// 平台使用模型目录的实际路由平台，而不是卡片的展示分类（例如“国模”）。
type PublicGroupMonitorProbePriority map[string][]string

var publicMonitorSnapshotDate = regexp.MustCompile(`[-_](\d{4}-\d{2}-\d{2}|\d{8})(\b|_)`)
var publicMonitorGeneration = regexp.MustCompile(`^(gpt|o[1-9]|claude|gemini|grok|deepseek|glm|kimi|minimax|moonshot|qwen|doubao|mimo|hy)(?:[-_](?:opus|sonnet|haiku|flash|pro|lite|v|k|m|seed))*[-_]?v?(\d+(?:\.\d+)*)?`)
var publicMonitorClaudeGeneration = regexp.MustCompile(`^claude(?:[-_](?:opus|sonnet|haiku))?[-_](\d+(?:[.-]\d+)*)`)

func publicMonitorModelGeneration(model string) (string, []int) {
	name := publicMonitorSnapshotDate.ReplaceAllString(strings.ToLower(lastSegment(model)), "")
	parts := publicMonitorGeneration.FindStringSubmatch(name)
	if len(parts) == 0 {
		return "", nil
	}
	version := parts[2]
	if len(parts[1]) == 2 && parts[1][0] == 'o' {
		return "o", []int{int(parts[1][1] - '0')}
	}
	if claude := publicMonitorClaudeGeneration.FindStringSubmatch(name); len(claude) > 0 {
		version = claude[1]
	}
	var out []int
	for _, part := range strings.FieldsFunc(version, func(r rune) bool { return r == '.' || r == '-' }) {
		n, err := strconv.Atoi(part)
		if err != nil {
			return parts[1], nil
		}
		out = append(out, n)
	}
	for len(out) > 0 && out[len(out)-1] == 0 {
		out = out[:len(out)-1]
	}
	return parts[1], out
}

func preferPublicMonitorModel(a, b PublicGroupMonitorModel) bool {
	if a.Available != b.Available {
		return a.Available
	}
	if (a.UnitPrice == nil) != (b.UnitPrice == nil) {
		return a.UnitPrice != nil
	}
	if a.UnitPrice != nil && *a.UnitPrice != *b.UnitPrice {
		return *a.UnitPrice < *b.UnitPrice
	}
	return a.Model < b.Model || a.Model == b.Model && a.Platform < b.Platform
}

func (g PublicGroupMonitorGroup) automaticProbeModel() PublicGroupMonitorModel {
	byPlatform := make(map[string]map[string]PublicGroupMonitorModel)
	for _, model := range g.Models {
		if !model.Available || model.probeUnsupported ||
			(g.RoutingPlatform != "" && g.RoutingPlatform != PlatformComposite && model.Platform != g.RoutingPlatform) {
			continue
		}
		if byPlatform[model.Platform] == nil {
			byPlatform[model.Platform] = make(map[string]PublicGroupMonitorModel)
		}
		byPlatform[model.Platform][model.Model] = model
	}
	var preferred, fallback PublicGroupMonitorModel
	for platform, models := range byPlatform {
		for _, id := range g.probePriority[platform] {
			if model, ok := models[id]; ok {
				if preferred.Model == "" || preferPublicMonitorModel(model, preferred) {
					preferred = model
				}
				break
			}
		}
		// 只在同系列比较版本：例如不能把 Claude 代号数字和其他模型系列硬比。
		latest := make(map[string][]int)
		for id := range models {
			family, version := publicMonitorModelGeneration(id)
			if slices.Compare(version, latest[family]) > 0 {
				latest[family] = version
			}
		}
		for id, model := range models {
			family, version := publicMonitorModelGeneration(id)
			// GPT 有可用代际时，不能因 o 系列旧别名的价格低而选回旧型号。
			if (family == "o" && len(latest["gpt"]) > 0) || model.UnitPrice == nil || !slices.Equal(version, latest[family]) {
				continue
			}
			if fallback.Model == "" || preferPublicMonitorModel(model, fallback) {
				fallback = model
			}
		}
	}
	if preferred.Model != "" {
		return preferred
	}
	return fallback
}

func (s *ChannelMonitorV2Service) PublicGroupMonitorProbePriority(ctx context.Context) (PublicGroupMonitorProbePriority, error) {
	return s.repo.ReadPublicGroupMonitorProbePriority(ctx)
}

func (s *ChannelMonitorV2Service) SavePublicGroupMonitorProbePriority(ctx context.Context, platform string, models []string) error {
	if platform == "" || len(models) > 100 {
		return ErrPublicGroupMonitorConfig
	}
	for _, id := range models {
		if id == "" || id != strings.TrimSpace(id) || len(id) > 256 {
			return ErrPublicGroupMonitorConfig
		}
	}
	// 空列表只清空此平台；没有关联分组的旧优先级也允许清理。
	if len(models) > 0 {
		rows, err := s.PublicGroupMonitorConfig(ctx)
		if err != nil {
			return err
		}
		allowed := make(map[string]bool)
		for _, row := range rows {
			for _, model := range row.Models {
				if model.Platform == platform {
					allowed[model.Model] = true
				}
			}
		}
		// 允许保留已经保存但暂时下架的项，不接受新增目录外项或重复项。
		for _, id := range rowsProbePriority(rows, platform) {
			allowed[id] = true
		}
		for _, id := range models {
			if !allowed[id] {
				return ErrPublicGroupMonitorConfig
			}
			delete(allowed, id)
		}
	}
	return s.repo.SavePublicGroupMonitorProbePriority(ctx, platform, models)
}

func rowsProbePriority(rows []PublicGroupMonitorGroup, platform string) []string {
	if len(rows) == 0 {
		return nil
	}
	return rows[0].probePriority[platform]
}
