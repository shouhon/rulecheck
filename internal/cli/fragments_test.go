package cli_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shouhon/rulecheck/internal/cli"
	"github.com/shouhon/rulecheck/internal/report"
)

func TestScanCheckFragmentsIssue7Scenario(t *testing.T) {
	dir := t.TempDir()
	doc := filepath.Join(dir, "improvement-progress.md")
	var body strings.Builder
	body.WriteString("# 改善一覧\n\n")
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&body, "- [IMP-%03d](#imp-%03d)\n", i, i)
	}
	body.WriteString("- [不在1](#imp-998)\n")
	body.WriteString("- [不在2](#imp-999)\n\n")
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&body, "<a id=\"imp-%03d\"></a>\n## IMP-%03d 項目\n\n", i, i)
	}
	if err := os.WriteFile(doc, []byte(body.String()), 0600); err != nil {
		t.Fatal(err)
	}

	// 既定動作では12件すべてが reference_fragment_skipped になる（互換性維持）。
	var stdout, stderr bytes.Buffer
	code := cli.Run([]string{"scan", "--rules", doc, "--summary", "--json"}, &stdout, &stderr)
	base := decodeReport(t, stdout.String())
	if code != 0 || stderr.Len() != 0 || base.SchemaVersion != 1 || base.ReferenceCounts != (report.ReferenceCounts{Skipped: 12}) {
		t.Fatalf("既定動作の互換性が崩れています: 終了コード=%d、結果=%+v、標準エラー=%q", code, base, stderr.String())
	}

	// --check-fragments 有効時は存在する10件が成功し、不在の2件をエラーとして検出する。
	stdout.Reset()
	stderr.Reset()
	code = cli.Run([]string{"scan", "--rules", doc, "--check-fragments", "--summary", "--json"}, &stdout, &stderr)
	checked := decodeReport(t, stdout.String())
	if code != 1 || stderr.Len() != 0 || checked.SchemaVersion != 1 || checked.Status != "failed" ||
		checked.Counts != (report.Counts{Error: 2}) ||
		checked.ReferenceCounts != (report.ReferenceCounts{Checked: 12, Passed: 10, Error: 2}) {
		t.Fatalf("--check-fragmentsのJSON結果が一致しません: 終了コード=%d、結果=%+v、標準エラー=%q", code, checked, stderr.String())
	}
	if len(checked.Results) != 1 || len(checked.Results[0].Findings) != 2 {
		t.Fatalf("不在アンカー2件の詳細が一致しません: %+v", checked.Results)
	}
	for _, f := range checked.Results[0].Findings {
		if f.Code != "reference_fragment_missing" || f.Category != report.Error || len(f.Paths) != 1 || f.Paths[0] != doc {
			t.Fatalf("不在アンカーの診断が一致しません: %+v", f)
		}
	}

	// --compact・--quiet との併用で同一文書内の不在アンカー2件が集約される。
	stdout.Reset()
	stderr.Reset()
	code = cli.Run([]string{"scan", "--rules", doc, "--check-fragments", "--quiet", "--compact"}, &stdout, &stderr)
	if code != 1 || stderr.Len() != 0 {
		t.Fatalf("--compact併用時の終了コードが一致しません: %d, %q", code, stderr.String())
	}
	text := stdout.String()
	wantHeader := fmt.Sprintf("  [エラー] reference_fragment_missing: 参照先の見出しまたはアンカーが見つかりません。（2件）\n    記述元: %q\n    親ディレクトリ: %q\n    参照先:\n      行 13: \"improvement-progress.md\"\n      行 14: \"improvement-progress.md\"\n", doc, dir)
	if !strings.Contains(text, wantHeader) || !strings.Contains(text, "参照: 検査対象 12 / 成功 10 / エラー 2 / 判定不能 0 / 対象外 0\n") {
		t.Fatalf("--compact併用時の通常表示が一致しません:\n%s", text)
	}
}

func TestScanCheckFragmentsValueIsNotAnOption(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cli.Run([]string{"scan", "--rules=--check-fragments", "--json"}, &stdout, &stderr)
	result := decodeReport(t, stdout.String())
	if code != 1 || stderr.Len() != 0 || len(result.Results) != 1 || result.Results[0].Target != "--check-fragments" {
		t.Fatalf("パスをフラグメント検査指定と誤認しています: %+v", result)
	}
}
