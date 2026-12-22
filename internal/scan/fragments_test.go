package scan_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shouhon/rulecheck/internal/report"
	"github.com/shouhon/rulecheck/internal/scan"
)

func TestFragmentCheckHeadingsAndExplicitAnchors(t *testing.T) {
	dir := t.TempDir()
	other := filepath.Join(dir, "other.md")
	write(t, other, "模擬秘密値\x00\n")
	file := filepath.Join(dir, "doc.md")
	body := strings.Join([]string{
		"# 日本語の見出し",
		"## 参照検査の件数（Issue #1）",
		"## 1. 利用場面と完成条件",
		"## ユーザーと日々の処理",
		"## Foo `bar_baz` *italic* [link](other.md)",
		"## 概要",
		"## 概要",
		"## 概要",
		"## 概要 1",
		`<a id="imp-001"></a>`,
		`<a name="imp-002"></a>`,
		`<span id='imp-003'></span>`,
		`<h2 id=imp-004>見出し</h2>`,
		"",
		"<a\n  id=\"imp-005\"></a>",
		`<a id="a&amp;b"></a>`,
		"",
		"<div>\n<a\n  id=\"imp-007\"\n></a>\n</div>",
		"",
		`## <a id="imp-006"></a>IMP-006 項目`,
		"",
		"[日本語](#日本語の見出し)",
		"[URL符号化](#%E6%97%A5%E6%9C%AC%E8%AA%9E%E3%81%AE%E8%A6%8B%E5%87%BA%E3%81%97)",
		"[括弧と番号](#参照検査の件数issue-1)",
		"[番号見出し](#1-利用場面と完成条件)",
		"[長音と踊り字](#ユーザーと日々の処理)",
		"[装飾とコード](#foo-bar_baz-italic-link)",
		"[重複0](#概要)",
		"[重複1](#概要-1)",
		"[重複2](#%E6%A6%82%E8%A6%81-2)",
		"[重複衝突](#概要-1-1)",
		"[明示id](#imp-001)",
		"[明示name](#imp-002)",
		"[単一引用](#imp-003)",
		"[引用なし](#imp-004)",
		"[複数行](#imp-005)",
		"[HTMLブロック複数行](#imp-007)",
		"[文字参照](#a&amp;b)",
		"[見出し内アンカー](#imp-006)",
		"[見出し内スラッグ](#imp-006-項目)",
		"[参照形式][ref-anchor]",
		"[空フラグメント](#)",
		"",
		"[ref-anchor]: #imp-001",
	}, "\n") + "\n"
	write(t, file, body)

	result := scan.Run(scan.Options{Rules: []string{file}, CheckFragments: true})
	if result.ExitCode() != 0 || result.Counts != (report.Counts{Skipped: 2}) || result.Coverage.References != report.Completed {
		t.Fatalf("有効な見出し・明示アンカーの照合に失敗しました: %+v", result)
	}
	// ローカルファイル参照1件(other.md) + 有効フラグメント20件 = 21件成功。
	// スキップはインラインコード1件 + 空フラグメント1件 = 2件。
	if result.ReferenceCounts != (report.ReferenceCounts{Checked: 21, Passed: 21, Skipped: 2}) {
		t.Fatalf("フラグメント照合時の参照件数が一致しません: %+v", result.ReferenceCounts)
	}
}

func TestFragmentCheckMissingExclusionsAndNoSecretLeak(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "doc.md")
	body := strings.Join([]string{
		"# 概要",
		"## Title {#custom-id}",
		"`<a id=\"in-code\"></a>`",
		"```md",
		"# in-fence",
		`<a id="in-fence-html"></a>`,
		"```",
		`<!-- <a id="in-comment"></a> -->`,
		`<div data-x="id='fake-attr'"></div>`,
		"",
		"[不存在](#模擬秘密値-999)",
		"[重複超過](#概要-1)",
		"[未対応属性構文](#custom-id)",
		"[コード内HTML](#in-code)",
		"[フェンス見出し](#in-fence)",
		"[フェンスHTML](#in-fence-html)",
		"[コメント内](#in-comment)",
		"[別属性値](#fake-attr)",
	}, "\n") + "\n"
	write(t, file, body)

	// 既定動作ではフラグメントを検査しない（後方互換性）。
	defaultResult := scan.Run(scan.Options{Rules: []string{file}})
	if defaultResult.ExitCode() != 0 || defaultResult.Counts.Error != 0 || defaultResult.Counts.Skipped != 10 {
		t.Fatalf("既定動作でフラグメントの扱いが変わっています: %+v", defaultResult)
	}

	// --check-fragments 有効時は8件すべてを reference_fragment_missing として検出する。
	result := scan.Run(scan.Options{Rules: []string{file}, CheckFragments: true})
	if result.ExitCode() != 1 || result.Counts != (report.Counts{Error: 8, Skipped: 2}) || result.Coverage.References != report.Completed {
		t.Fatalf("不在アンカー・除外対象の検出が一致しません: %+v", result)
	}
	if result.ReferenceCounts != (report.ReferenceCounts{Checked: 8, Error: 8, Skipped: 2}) {
		t.Fatalf("不在アンカーの参照件数が一致しません: %+v", result.ReferenceCounts)
	}
	for _, f := range result.Results[0].Findings {
		if f.Category == report.Skipped {
			continue
		}
		if f.Code != "reference_fragment_missing" || f.Category != report.Error || len(f.Paths) != 1 || f.Paths[0] != file {
			t.Fatalf("不在アンカーの診断内容が一致しません: %+v", f)
		}
	}
	raw, _ := json.Marshal(result)
	if strings.Contains(string(raw), "模擬秘密値") || strings.Contains(string(raw), "custom-id") || strings.Contains(string(raw), "in-comment") {
		t.Fatal("フラグメント名や本文の秘密値が診断へ漏れています")
	}
}

func TestFragmentCheckUnsupportedFormats(t *testing.T) {
	dir := t.TempDir()
	other := filepath.Join(dir, "other.md")
	write(t, other, "# 見出し\n")
	file := filepath.Join(dir, "doc.md")

	for _, link := range []string{
		"[テキストフラグメント](#:~:text=模擬秘密値)",
		"[複合テキストフラグメント](#見出し:~:text=模擬秘密値)",
		"[不正符号化](#bad%zz)",
		"[制御文字](#%00)",
		"[別ファイルテキスト](other.md#:~:text=模擬秘密値)",
		"[別ファイル不正符号化](other.md#bad%zz)",
	} {
		t.Run(link, func(t *testing.T) {
			write(t, file, "# 見出し\n"+link+"\n")
			result := scan.Run(scan.Options{Rules: []string{file, other}, CheckFragments: true})
			if result.ExitCode() != 2 || result.Counts.Unknown != 1 || result.Coverage.References != report.Partial {
				t.Fatalf("未対応フラグメント形式を判定不能にしていません: %+v", result)
			}
			if !hasCode(result.Results[0], "reference_unsupported", report.Unknown) {
				t.Fatalf("未対応フラグメントの診断コードが一致しません: %+v", result.Results[0].Findings)
			}
			raw, _ := json.Marshal(result)
			if strings.Contains(string(raw), "模擬秘密値") {
				t.Fatal("未対応フラグメントの値が診断へ漏れています")
			}
		})
	}
}

func TestFragmentCheckCrossFileAndReadOnlyBoundary(t *testing.T) {
	dir := t.TempDir()
	docA := filepath.Join(dir, "a.md")
	docB := filepath.Join(dir, "b.md")
	unlisted := filepath.Join(dir, "unlisted.md")
	subDir := filepath.Join(dir, "subdir")
	if err := os.Mkdir(subDir, 0700); err != nil {
		t.Fatal(err)
	}
	write(t, unlisted, "模擬秘密値\x00\n# 読んではいけない見出し\n")
	write(t, docB, "# 相手の見出し\n<a id=\"target-anchor\"></a>\n")
	write(t, docA, strings.Join([]string{
		"# 自分の見出し",
		"[自ファイルパス](a.md#自分の見出し)",
		"[相手の見出し](b.md#相手の見出し)",
		"[相手の明示アンカー](b.md#target-anchor)",
		"[相手の不在アンカー](b.md#missing-anchor)",
		"[対象外ファイル](unlisted.md#存在しない見出し)",
		"[ディレクトリ](subdir/#anchor)",
		"[空フラグメント](b.md#)",
	}, "\n")+"\n")

	// 引数の順序を変えても結果が一致する。
	first := scan.Run(scan.Options{Rules: []string{docA, docB}, CheckFragments: true})
	second := scan.Run(scan.Options{Rules: []string{docB, docA}, CheckFragments: true})
	firstJSON, _ := json.Marshal(first)
	secondJSON, _ := json.Marshal(second)
	if string(firstJSON) != string(secondJSON) {
		t.Fatalf("対象指定順でフラグメント照合結果が変わりました:\n%s\n%s", firstJSON, secondJSON)
	}
	if first.ExitCode() != 1 || first.Counts != (report.Counts{Error: 1, Skipped: 3}) || first.Coverage.References != report.Completed {
		t.Fatalf("対象間参照と対象外境界の判定が一致しません: %+v", first)
	}
	// Checked=7: 自ファイル成功1 + 相手成功2 + 相手不在エラー1 + 対象外パス成功1 + ディレクトリ成功1 + 空フラグメントパス成功1
	if first.ReferenceCounts != (report.ReferenceCounts{Checked: 7, Passed: 6, Error: 1, Skipped: 3}) {
		t.Fatalf("対象間参照の件数が一致しません: %+v", first.ReferenceCounts)
	}
	if !hasCode(first.Results[0], "reference_fragment_missing", report.Error) {
		t.Fatalf("相手の不在アンカーが検出されていません: %+v", first.Results[0].Findings)
	}
	if strings.Contains(string(firstJSON), "模擬秘密値") {
		t.Fatal("検査対象外ファイルの本文が出力へ漏れています")
	}

	// ハードリンク経由の同一ファイル参照も照合できる。
	hardlink := filepath.Join(dir, "a-hardlink.md")
	if err := os.Link(docA, hardlink); err == nil {
		write(t, docA, "# 自分の見出し\n[ハードリンク経由](a-hardlink.md#自分の見出し)\n")
		hlResult := scan.Run(scan.Options{Rules: []string{docA}, CheckFragments: true})
		if hlResult.ExitCode() != 0 || hlResult.Counts != (report.Counts{}) || hlResult.ReferenceCounts != (report.ReferenceCounts{Checked: 1, Passed: 1}) {
			t.Fatalf("ハードリンク経由の同一ファイルフラグメント照合に失敗しました: %+v", hlResult)
		}
	}
}

func TestFragmentCheckSkillMetadataBoundary(t *testing.T) {
	dir := t.TempDir()
	skillDir := filepath.Join(dir, "good-skill")
	brokenSkillDir := filepath.Join(dir, "broken-skill")
	write(t, filepath.Join(skillDir, "SKILL.md"), "---\nname: good-skill\ndescription: \"# yaml-heading <a id='yaml-anchor'></a>\"\n---\n# 本文見出し\n")
	write(t, filepath.Join(brokenSkillDir, "SKILL.md"), "---\nname: broken-skill\ndescription: 終端なし\n# 本文見出し\n")
	caller := filepath.Join(dir, "caller.md")
	write(t, caller, strings.Join([]string{
		"[本文見出し](good-skill/SKILL.md#本文見出し)",
		"[YAML見出しは除外](good-skill/SKILL.md#yaml-heading)",
		"[YAMLアンカーは除外](good-skill/SKILL.md#yaml-anchor)",
		"[未解析スキル](broken-skill/SKILL.md#本文見出し)",
	}, "\n")+"\n")

	result := scan.Run(scan.Options{
		Rules:          []string{caller},
		SkillDirs:      []string{skillDir, brokenSkillDir},
		CheckFragments: true,
	})
	if result.ExitCode() != 2 || result.Coverage.References != report.Partial {
		t.Fatalf("スキルメタデータ境界と未解析スキルの判定が一致しません: %+v", result)
	}
	var callerResult report.Result
	for _, r := range result.Results {
		if r.Kind == "rules" {
			callerResult = r
		}
	}
	missingCount, unresolvedCount := 0, 0
	for _, f := range callerResult.Findings {
		if f.Code == "reference_fragment_missing" && f.Category == report.Error {
			missingCount++
		}
		if f.Code == "reference_unresolved" && f.Category == report.Unknown {
			unresolvedCount++
		}
	}
	if missingCount != 2 || unresolvedCount != 1 {
		t.Fatalf("YAML除外または未解析スキル参照の診断が一致しません: %+v", callerResult.Findings)
	}
}
