package scan

import (
	"bytes"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

type anchorTargetState int

const (
	anchorTargetNotScanned anchorTargetState = iota
	anchorTargetUnparsed
	anchorTargetParsed
)

type anchorTargetEntry struct {
	state   anchorTargetState
	kind    string
	info    fs.FileInfo
	anchors map[string]struct{}
}

// fragmentIndex は明示された検査対象から抽出したアンカー集合を実体パス別に保持する。
// 検査対象外のファイル本文は開かない。
type fragmentIndex struct {
	targets map[string]anchorTargetEntry
	entries []anchorTargetEntry
}

func newFragmentIndex() *fragmentIndex {
	return &fragmentIndex{targets: make(map[string]anchorTargetEntry)}
}

func (idx *fragmentIndex) markTarget(resolvedPath string, info fs.FileInfo) {
	if _, exists := idx.targets[resolvedPath]; !exists {
		entry := anchorTargetEntry{state: anchorTargetUnparsed, info: info}
		idx.targets[resolvedPath] = entry
		idx.entries = append(idx.entries, entry)
	}
}

func (idx *fragmentIndex) register(resolvedPath, kind string, info fs.FileInfo, anchors map[string]struct{}) {
	entry, exists := idx.targets[resolvedPath]
	// 同一実体が指示ファイルとスキルの両方で指定された場合は、先頭メタデータを除いたスキル側の解析結果を優先する。
	if exists && entry.state == anchorTargetParsed && entry.kind == "skill" && kind != "skill" {
		return
	}
	updated := anchorTargetEntry{
		state:   anchorTargetParsed,
		kind:    kind,
		info:    info,
		anchors: anchors,
	}
	idx.targets[resolvedPath] = updated
	for i := range idx.entries {
		if idx.entries[i].info != nil && info != nil && os.SameFile(idx.entries[i].info, info) {
			idx.entries[i] = updated
			return
		}
	}
	idx.entries = append(idx.entries, updated)
}

func (idx *fragmentIndex) lookup(resolvedPath string, info fs.FileInfo) (map[string]struct{}, anchorTargetState) {
	if entry, exists := idx.targets[resolvedPath]; exists {
		return entry.anchors, entry.state
	}
	// ハードリンク等で実体パス文字列が異なる場合も、取得済みのFileInfoで同一実体を照合する。
	if info != nil {
		for _, entry := range idx.entries {
			if entry.info != nil && os.SameFile(entry.info, info) {
				return entry.anchors, entry.state
			}
		}
	}
	return nil, anchorTargetNotScanned
}

// extractAnchors は解析済みのMarkdown構文木からGitHub互換の見出しスラッグと明示HTMLアンカーを抽出する。
// コード領域とHTMLコメント内からはアンカーを抽出しない。
func extractAnchors(doc ast.Node, body []byte) map[string]struct{} {
	anchors := make(map[string]struct{})
	usedHeadingSlugs := make(map[string]bool)
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := node.(type) {
		case *ast.CodeSpan, *ast.CodeBlock, *ast.FencedCodeBlock:
			return ast.WalkSkipChildren, nil
		case *ast.Heading:
			if base := githubHeadingSlug(headingPlainText(n, body)); base != "" {
				candidate := base
				for i := 1; usedHeadingSlugs[candidate]; i++ {
					candidate = fmt.Sprintf("%s-%d", base, i)
				}
				usedHeadingSlugs[candidate] = true
				anchors[candidate] = struct{}{}
			}
		case *ast.RawHTML:
			extractHTMLAnchors(joinSegments(n.Segments, body), anchors)
		case *ast.HTMLBlock:
			extractHTMLAnchors(joinSegments(n.Lines(), body), anchors)
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return anchors
}

func headingPlainText(heading *ast.Heading, body []byte) string {
	var buf bytes.Buffer
	_ = ast.Walk(heading, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering || node == heading {
			return ast.WalkContinue, nil
		}
		switch n := node.(type) {
		case *ast.CodeSpan:
			for child := n.FirstChild(); child != nil; child = child.NextSibling() {
				if t, ok := child.(*ast.Text); ok {
					buf.Write(t.Segment.Value(body))
					if t.SoftLineBreak() || t.HardLineBreak() {
						buf.WriteByte(' ')
					}
				}
			}
			return ast.WalkSkipChildren, nil
		case *ast.RawHTML:
			return ast.WalkSkipChildren, nil
		case *ast.Text:
			seg := n.Segment.Value(body)
			resolved := util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations(seg)))
			buf.Write(resolved)
			if n.SoftLineBreak() || n.HardLineBreak() {
				buf.WriteByte(' ')
			}
		case *ast.String:
			buf.Write(n.Value)
		case *ast.AutoLink:
			buf.Write(n.Label(body))
		}
		return ast.WalkContinue, nil
	})
	return buf.String()
}

// githubHeadingSlug はGitHub互換の見出しスラッグを生成する。
// 文字・結合記号・数字・アンダースコア・ハイフンを残し、ASCII空白とタブをハイフンへ変換し、その他の記号を取り除く。
func githubHeadingSlug(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	lowered := strings.ToLower(trimmed)
	var b strings.Builder
	b.Grow(len(lowered))
	for _, r := range lowered {
		switch {
		case unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || r == '_' || r == '-':
			b.WriteRune(r)
		case r == ' ' || r == '\t':
			b.WriteByte('-')
		}
	}
	return b.String()
}

// joinSegments は複数行に分かれたHTML断片の行境界を保って連結する。
func joinSegments(segments *text.Segments, body []byte) []byte {
	if segments == nil || segments.Len() == 0 {
		return nil
	}
	if segments.Len() == 1 {
		seg := segments.At(0)
		return seg.Value(body)
	}
	var buf bytes.Buffer
	for i := range segments.Len() {
		seg := segments.At(i)
		part := seg.Value(body)
		if i > 0 && buf.Len() > 0 && buf.Bytes()[buf.Len()-1] != '\n' {
			buf.WriteByte('\n')
		}
		buf.Write(part)
	}
	return buf.Bytes()
}

// extractHTMLAnchors はコメントを除いたHTML断片の開始タグから id 属性および a 要素の name 属性を抽出する。
func extractHTMLAnchors(raw []byte, anchors map[string]struct{}) {
	cleaned := htmlComment.ReplaceAll(raw, nil)
	n := len(cleaned)
	for i := 0; i < n; i++ {
		if cleaned[i] != '<' {
			continue
		}
		i++
		if i >= n {
			break
		}
		// 終了タグ・宣言・処理命令は飛ばす。連続する '<' は次文字を再検査する。
		if cleaned[i] == '<' {
			i--
			continue
		}
		if !isASCIIAlpha(cleaned[i]) {
			continue
		}
		tagStart := i
		for i < n && isHTMLTagChar(cleaned[i]) {
			i++
		}
		tagName := strings.ToLower(string(cleaned[tagStart:i]))
		// タグ属性を末尾の '>' まで走査する。
		for i < n {
			for i < n && isHTMLSpace(cleaned[i]) {
				i++
			}
			if i >= n || cleaned[i] == '>' {
				break
			}
			if cleaned[i] == '/' {
				i++
				if i < n && cleaned[i] == '>' {
					break
				}
				continue
			}
			attrStart := i
			for i < n && !isHTMLSpace(cleaned[i]) && cleaned[i] != '=' && cleaned[i] != '>' && cleaned[i] != '/' {
				i++
			}
			if i == attrStart {
				i++
				continue
			}
			attrName := strings.ToLower(string(cleaned[attrStart:i]))
			for i < n && isHTMLSpace(cleaned[i]) {
				i++
			}
			if i >= n || cleaned[i] != '=' {
				continue
			}
			i++ // '='
			for i < n && isHTMLSpace(cleaned[i]) {
				i++
			}
			if i >= n || cleaned[i] == '>' {
				break
			}
			var valBytes []byte
			if cleaned[i] == '"' || cleaned[i] == '\'' {
				quote := cleaned[i]
				i++
				valStart := i
				for i < n && cleaned[i] != quote {
					i++
				}
				valBytes = cleaned[valStart:i]
				if i < n && cleaned[i] == quote {
					i++
				}
			} else {
				valStart := i
				for i < n && !isHTMLSpace(cleaned[i]) && cleaned[i] != '>' {
					if cleaned[i] == '/' && i+1 < n && cleaned[i+1] == '>' {
						break
					}
					i++
				}
				valBytes = cleaned[valStart:i]
			}
			if attrName == "id" || (tagName == "a" && attrName == "name") {
				decoded := string(util.ResolveEntityNames(util.ResolveNumericReferences(valBytes)))
				if isValidHTMLAnchorID(decoded) {
					anchors[decoded] = struct{}{}
				}
			}
		}
	}
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func isHTMLTagChar(b byte) bool {
	return isASCIIAlpha(b) || (b >= '0' && b <= '9') || b == '-' || b == ':'
}

func isHTMLSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n' || b == '\f'
}

func isValidHTMLAnchorID(id string) bool {
	if id == "" || !utf8.ValidString(id) {
		return false
	}
	return !strings.ContainsFunc(id, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	})
}

// decodeFragment はフラグメント文字列の未対応形式とURL符号化を検査し、照合用のアンカー名を返す。
func decodeFragment(rawFrag string) (string, bool, string) {
	if strings.Contains(rawFrag, ":~:") {
		return "", false, "テキストフラグメントなどの特殊なフラグメント形式は未対応です。"
	}
	decoded, err := url.PathUnescape(rawFrag)
	if err != nil || !utf8.ValidString(decoded) || strings.ContainsFunc(decoded, unicode.IsControl) || decoded == "" {
		return "", false, "フラグメントの表記を解釈できません。"
	}
	return decoded, true, ""
}
