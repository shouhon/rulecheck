package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/shouhon/rulecheck/internal/report"
)

type compactGroupKey struct {
	category report.Category
	code     string
	message  string
	source   string
	parent   string
}

type compactGroupItem struct {
	line int
	base string
}

func writeReport(result report.Report, asJSON, compact bool, stdout, stderr io.Writer) int {
	var err error
	if asJSON {
		err = json.NewEncoder(stdout).Encode(result)
	} else {
		var text strings.Builder
		status := map[string]string{
			"passed": "検査完了", "warning": "注意あり", "failed": "エラーあり", "incomplete": "検査未完了",
		}
		categories := map[report.Category]string{
			report.Error: "エラー", report.Warning: "注意", report.Unknown: "判定不能", report.Skipped: "対象外",
		}
		kinds := map[string]string{"rules": "指示ファイル", "skills": "スキルの親ディレクトリ", "skill": "スキル", "command": "CLI"}
		fmt.Fprintln(&text, status[result.Status])
		if result.TargetCount != nil {
			fmt.Fprintf(&text, "検査対象: %d件\n", *result.TargetCount)
		}
		for _, target := range result.Results {
			fmt.Fprintf(&text, "対象: %s %q\n", kinds[target.Kind], target.Target)
			if target.ResolvedPath != "" {
				fmt.Fprintf(&text, "  実体: %q\n", target.ResolvedPath)
			}
			if len(target.Aliases) > 1 {
				fmt.Fprintf(&text, "  別名: %q\n", target.Aliases)
			}
			for _, link := range target.Links {
				fmt.Fprintf(&text, "  共有リンク: %q → %q\n", link.Path, link.Target)
			}
			writeFindings(&text, target.Findings, categories, compact)
		}
		if len(result.SkippedSummary) > 0 {
			fmt.Fprintln(&text, "対象外の内訳:")
			for _, skipped := range result.SkippedSummary {
				fmt.Fprintf(&text, "  %s: %d件\n", skipped.Code, skipped.Count)
			}
			if result.TargetCount == nil {
				fmt.Fprintln(&text, "対象外の詳細は --summary を外して確認してください。")
			}
		}
		if result.Coverage.References != report.NotRequested && result.Coverage.References != report.NotRun {
			counts := result.ReferenceCounts
			fmt.Fprintf(&text, "参照: 検査対象 %d / 成功 %d / エラー %d / 判定不能 %d / 対象外 %d\n",
				counts.Checked, counts.Passed, counts.Error, counts.Unknown, counts.Skipped)
		}
		fmt.Fprintf(&text, "件数: エラー %d / 注意 %d / 判定不能 %d / 対象外 %d\n",
			result.Counts.Error, result.Counts.Warning, result.Counts.Unknown, result.Counts.Skipped)
		_, err = io.WriteString(stdout, text.String())
	}
	if err != nil {
		fmt.Fprintln(stderr, "検査結果を出力できませんでした。")
		return 2
	}
	return result.ExitCode()
}

func writeFindings(text *strings.Builder, findings []report.Finding, categories map[report.Category]string, compact bool) {
	var groups map[compactGroupKey][]compactGroupItem
	var emitted map[compactGroupKey]bool
	if compact {
		groups = make(map[compactGroupKey][]compactGroupItem)
		emitted = make(map[compactGroupKey]bool)
		for _, finding := range findings {
			if key, base, ok := compactKey(finding); ok {
				groups[key] = append(groups[key], compactGroupItem{line: finding.Line, base: base})
			}
		}
	}
	for _, finding := range findings {
		if compact {
			if key, _, ok := compactKey(finding); ok && len(groups[key]) >= 2 {
				if emitted[key] {
					continue
				}
				emitted[key] = true
				items := groups[key]
				fmt.Fprintf(text, "  [%s] %s: %s（%d件）\n", categories[finding.Category], finding.Code, finding.Message, len(items))
				fmt.Fprintf(text, "    記述元: %q\n", finding.Source)
				fmt.Fprintf(text, "    親ディレクトリ: %q\n", key.parent)
				fmt.Fprintln(text, "    参照先:")
				for _, item := range items {
					fmt.Fprintf(text, "      行 %d: %q\n", item.line, item.base)
				}
				continue
			}
		}
		fmt.Fprintf(text, "  [%s] %s: %s\n", categories[finding.Category], finding.Code, finding.Message)
		if finding.Source != "" && finding.Line > 0 {
			fmt.Fprintf(text, "    記述元: %q 行 %d\n", finding.Source, finding.Line)
		}
		if len(finding.Paths) > 0 {
			fmt.Fprintf(text, "    関係するパス: %q\n", finding.Paths)
		}
	}
}

func compactKey(finding report.Finding) (compactGroupKey, string, bool) {
	if !strings.HasPrefix(finding.Code, "reference_") || finding.Source == "" || finding.Line <= 0 || len(finding.Paths) != 1 {
		return compactGroupKey{}, "", false
	}
	parent, base, ok := splitReferencePath(finding.Paths[0])
	if !ok {
		return compactGroupKey{}, "", false
	}
	return compactGroupKey{
		category: finding.Category,
		code:     finding.Code,
		message:  finding.Message,
		source:   finding.Source,
		parent:   parent,
	}, base, true
}

func splitReferencePath(path string) (string, string, bool) {
	if path == "" || strings.HasSuffix(path, "/") || strings.HasSuffix(path, `\`) {
		return "", "", false
	}
	cleaned := filepath.Clean(path)
	dir := filepath.Dir(cleaned)
	base := filepath.Base(cleaned)
	if dir == "" || dir == "." || dir == cleaned || base == "" || base == "." || base == ".." || strings.ContainsAny(base, `/\`) {
		return "", "", false
	}
	if filepath.Join(dir, base) != cleaned {
		return "", "", false
	}
	return dir, base, true
}
