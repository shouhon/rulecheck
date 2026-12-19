package cli_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/shouhon/rulecheck/internal/cli"
	"github.com/shouhon/rulecheck/internal/report"
)

func TestScanCompactIssue5Repro(t *testing.T) {
	dir := t.TempDir()
	work := filepath.Join(dir, "work")
	if err := os.MkdirAll(work, 0700); err != nil {
		t.Fatal(err)
	}
	rules := filepath.Join(work, "rules.md")
	var body strings.Builder
	for i := 1; i <= 13; i++ {
		fmt.Fprintf(&body, "[sample %d](../bundle/docs/file-%d.md)\n", i, i)
	}
	if err := os.WriteFile(rules, []byte(body.String()), 0600); err != nil {
		t.Fatal(err)
	}

	run := func(args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if code := cli.Run(append([]string{"scan", "--rules", rules}, args...), &stdout, &stderr); code != 1 || stderr.Len() != 0 {
			t.Fatalf("終了コード=%d、標準エラー=%q", code, stderr.String())
		}
		return stdout.String()
	}

	quietText := run("--quiet")
	compactText := run("--quiet", "--compact")
	if compactText != run("--compact", "--quiet", "--compact") {
		t.Fatal("--compactの指定順や重複で出力が変わっています")
	}
	if got := strings.Count(quietText, "\n"); got != 45 {
		t.Fatalf("既存の--quiet出力行数が変わっています: %d\n%s", got, quietText)
	}
	if got := strings.Count(compactText, "\n"); got >= 30 {
		t.Fatalf("--compactで出力行数が十分に減っていません: %d\n%s", got, compactText)
	}
	parent := filepath.Join(dir, "bundle", "docs")
	wantHeader := fmt.Sprintf("  [エラー] reference_missing: 指定された対象が存在しません。（13件）\n    記述元: %q\n    親ディレクトリ: %q\n    参照先:\n", rules, parent)
	if !strings.Contains(compactText, wantHeader) {
		t.Fatalf("グループ見出しが一致しません:\n%s", compactText)
	}
	if strings.Count(compactText, "reference_missing:") != 1 || strings.Count(compactText, "記述元: ") != 1 || strings.Count(compactText, strconv.Quote(parent)) != 1 {
		t.Fatalf("記述元・診断・親ディレクトリが1回にまとまっていません:\n%s", compactText)
	}
	for i := 1; i <= 13; i++ {
		wantItem := fmt.Sprintf("      行 %d: %q\n", i, fmt.Sprintf("file-%d.md", i))
		if !strings.Contains(compactText, wantItem) {
			t.Fatalf("行と参照先の対応が欠けています: %q\n%s", wantItem, compactText)
		}
	}
	if !strings.Contains(compactText, "参照: 検査対象 13 / 成功 0 / エラー 13 / 判定不能 0 / 対象外 0\n") ||
		!strings.Contains(compactText, "件数: エラー 13 / 注意 0 / 判定不能 0 / 対象外 0\n") {
		t.Fatalf("件数表示が一致しません:\n%s", compactText)
	}

	// JSON出力は--compactの有無で完全一致する。
	if run("--json") != run("--json", "--compact") {
		t.Fatal("--compactで通常のJSON出力が変わっています")
	}
	quietJSON := run("--quiet", "--json")
	if quietJSON != run("--quiet", "--compact", "--json") {
		t.Fatal("--compactで--quiet時のJSON出力が変わっています")
	}
	decoded := decodeReport(t, quietJSON)
	if decoded.ReferenceCounts != (report.ReferenceCounts{Checked: 13, Error: 13}) || decoded.Counts != (report.Counts{Error: 13}) {
		t.Fatalf("JSONの件数が一致しません: %+v", decoded)
	}
}

func TestScanCompactMixedDocumentsDiagnosticsAndDuplicates(t *testing.T) {
	dir := t.TempDir()
	work := filepath.Join(dir, "work")
	if err := os.MkdirAll(work, 0700); err != nil {
		t.Fatal(err)
	}
	docA := filepath.Join(work, "a.md")
	docB := filepath.Join(work, "b.md")
	// 同一親2件（途中に未対応表記・別親1件・外部URLを挟む）、同一リンクの重複3回、日本語・空白、別文書。
	bodyA := strings.Join([]string{
		"[1](../docs/alpha.md)",
		"[[未対応の独自参照]]",
		"[外部](https://example.invalid/模擬秘密値)",
		"[単独](../single/only.md)",
		"[2](../docs/beta.md)",
		"[重複1](../dup/same.md) と [重複2](../dup/same.md)",
		"[空白](<../日本語 親/資料 1.md>)",
		"[重複3](../dup/same.md)",
		"[空白2](<../日本語 親/資料 2.md>)",
	}, "\n") + "\n"
	bodyB := "[b1](../docs/gamma.md)\n[b2](../docs/delta.md)\n"
	if err := os.WriteFile(docA, []byte(bodyA), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(docB, []byte(bodyB), 0600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := cli.Run([]string{"scan", "--rules", docA, "--rules", docB, "--quiet", "--compact"}, &stdout, &stderr)
	if code != 2 || stderr.Len() != 0 {
		t.Fatalf("終了コード=%d、標準エラー=%q", code, stderr.String())
	}
	text := stdout.String()
	if strings.Contains(text, "模擬秘密値") {
		t.Fatal("本文や外部URLの模擬秘密値が出力されています")
	}

	// 文書a: docs(2件)・dup(3件)・日本語 親(2件)はグループ化、single(1件)と未対応表記(1件)は個別表示。
	docsDir := filepath.Join(dir, "docs")
	dupDir := filepath.Join(dir, "dup")
	jpDir := filepath.Join(dir, "日本語 親")
	singleFile := filepath.Join(dir, "single", "only.md")
	for _, want := range []string{
		fmt.Sprintf("  [エラー] reference_missing: 指定された対象が存在しません。（2件）\n    記述元: %q\n    親ディレクトリ: %q\n    参照先:\n      行 1: \"alpha.md\"\n      行 5: \"beta.md\"\n", docA, docsDir),
		fmt.Sprintf("  [判定不能] reference_unsupported: リンクに似た記述を対応するMarkdown参照として解釈できません。\n    記述元: %q 行 2\n", docA),
		fmt.Sprintf("  [エラー] reference_missing: 指定された対象が存在しません。\n    記述元: %q 行 4\n    関係するパス: [%q]\n", docA, singleFile),
		fmt.Sprintf("  [エラー] reference_missing: 指定された対象が存在しません。（3件）\n    記述元: %q\n    親ディレクトリ: %q\n    参照先:\n      行 6: \"same.md\"\n      行 6: \"same.md\"\n      行 8: \"same.md\"\n", docA, dupDir),
		fmt.Sprintf("  [エラー] reference_missing: 指定された対象が存在しません。（2件）\n    記述元: %q\n    親ディレクトリ: %q\n    参照先:\n      行 7: \"資料 1.md\"\n      行 9: \"資料 2.md\"\n", docA, jpDir),
		fmt.Sprintf("  [エラー] reference_missing: 指定された対象が存在しません。（2件）\n    記述元: %q\n    親ディレクトリ: %q\n    参照先:\n      行 1: \"gamma.md\"\n      行 2: \"delta.md\"\n", docB, docsDir),
		"参照: 検査対象 11 / 成功 0 / エラー 10 / 判定不能 1 / 対象外 1\n",
		"件数: エラー 10 / 注意 0 / 判定不能 1 / 対象外 1\n",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("期待する出力がありません:\n--- 期待 ---\n%s\n--- 実際 ---\n%s", want, text)
		}
	}

	// JSONは--compactなしで一致する。
	var jsonPlain, jsonCompact bytes.Buffer
	if cli.Run([]string{"scan", "--rules", docA, "--rules", docB, "--quiet", "--json"}, &jsonPlain, &stderr) != 2 ||
		cli.Run([]string{"scan", "--rules", docA, "--rules", docB, "--quiet", "--compact", "--json"}, &jsonCompact, &stderr) != 2 {
		t.Fatal("JSON出力の終了コードが一致しません")
	}
	if jsonPlain.String() != jsonCompact.String() {
		t.Fatal("混在ケースで--compactによりJSON出力が変わっています")
	}
}

func TestScanCompactTrailingSeparatorFallback(t *testing.T) {
	dir := t.TempDir()
	doc := filepath.Join(dir, "rules.md")
	missingDir := filepath.ToSlash(filepath.Join(dir, "missing")) + "/"
	body := fmt.Sprintf("[a](%s)\n[b](%s)\n", missingDir, missingDir)
	if err := os.WriteFile(doc, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := cli.Run([]string{"scan", "--rules", doc, "--compact"}, &stdout, &stderr)
	if code != 1 || stderr.Len() != 0 {
		t.Fatalf("終了コード=%d、標準エラー=%q", code, stderr.String())
	}
	text := stdout.String()
	if strings.Contains(text, "親ディレクトリ:") || strings.Count(text, "関係するパス:") != 2 {
		t.Fatalf("末尾区切り付き絶対パスを誤って分解しています:\n%s", text)
	}
}

func TestScanCompactValueIsNotAnOption(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cli.Run([]string{"scan", "--rules=--compact", "--json"}, &stdout, &stderr)
	result := decodeReport(t, stdout.String())
	if code != 1 || stderr.Len() != 0 || len(result.Results) != 1 || result.Results[0].Target != "--compact" {
		t.Fatalf("パスを短縮表示の指定と誤認しています: %+v", result)
	}
}
