package main

import (
	"regexp"
	"strconv"
	"strings"
)

const notificationRuneLimit = 420

var (
	reFenceLine        = regexp.MustCompile(`^\s*(` + "```" + `+|~~~+)`)
	reHeading          = regexp.MustCompile(`^\s{0,3}#{1,6}\s*`)
	reHeadingTail      = regexp.MustCompile(`\s+#+\s*$`)
	reHorizontalRule   = regexp.MustCompile(`^\s{0,3}(?:-{3,}|\*{3,}|_{3,})\s*$`)
	reBlockquote       = regexp.MustCompile(`^\s{0,3}>\s?`)
	reUnorderedList    = regexp.MustCompile(`^(\s*)[-*+]\s+`)
	reOrderedList      = regexp.MustCompile(`^(\s*)(\d+)[.)]\s+`)
	reInlineCode       = regexp.MustCompile("`([^`\\n]+)`")
	reMarkdownLink     = regexp.MustCompile(`!?\[([^\]]*)\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	reAutolink         = regexp.MustCompile(`<((?:https?|mailto):[^>\s]+)>`)
	reBoldStar         = regexp.MustCompile(`\*\*([^*\n]+)\*\*`)
	reBoldUnderscore   = regexp.MustCompile(`__([^_\n]+)__`)
	reStrike           = regexp.MustCompile(`~~([^~\n]+)~~`)
	reItalicStar       = regexp.MustCompile(`\*([^*\n]+)\*`)
	reItalicUnderscore = regexp.MustCompile(`(^|[^A-Za-z0-9])_([^_\n]+)_([^A-Za-z0-9]|$)`)
	reEscapedMarkdown  = regexp.MustCompile(`\\([\\` + "`" + `*_{}\[\]()#+\-.!])`)
	reBlankLines       = regexp.MustCompile(`\n{3,}`)
)

// plainNotification converts a model reply into a compact plain-text phone
// notification. The original reply remains in the OpenCode chat; only the
// outbound notification body is transformed.
func plainNotification(text string) string {
	plain := markdownToPlain(text)
	plain = strings.TrimSpace(plain)
	runes := []rune(plain)
	if len(runes) > notificationRuneLimit {
		plain = string(runes[:notificationRuneLimit-1]) + "…"
	}
	return strings.TrimSpace(plain)
}

func markdownToPlain(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	var out []string
	inFence := false
	for _, raw := range lines {
		if reFenceLine.MatchString(raw) {
			inFence = !inFence
			continue
		}
		if inFence {
			out = append(out, raw)
			continue
		}
		line := raw
		if reHorizontalRule.MatchString(line) {
			out = append(out, "")
			continue
		}
		for reBlockquote.MatchString(line) {
			line = reBlockquote.ReplaceAllString(line, "")
		}
		if reHeading.MatchString(line) {
			line = reHeading.ReplaceAllString(line, "")
			line = reHeadingTail.ReplaceAllString(line, "")
		}
		if m := reUnorderedList.FindStringSubmatch(line); m != nil {
			line = m[1] + "- " + line[len(m[0]):]
		} else if m := reOrderedList.FindStringSubmatch(line); m != nil {
			line = m[1] + m[2] + ". " + line[len(m[0]):]
		}
		line = strings.TrimRight(line, " \t")
		out = append(out, stripInlineMarkdown(line))
	}
	plain := strings.Join(out, "\n")
	plain = reBlankLines.ReplaceAllString(plain, "\n\n")
	return strings.Trim(plain, "\n")
}

func stripInlineMarkdown(line string) string {
	// Protect inline code so emphasis/link rules do not alter code contents.
	var codes []string
	line = reInlineCode.ReplaceAllStringFunc(line, func(s string) string {
		m := reInlineCode.FindStringSubmatch(s)
		code := m[1]
		codes = append(codes, code)
		return "\x00CODE" + strconv.Itoa(len(codes)-1) + "\x00"
	})
	line = reMarkdownLink.ReplaceAllStringFunc(line, func(s string) string {
		m := reMarkdownLink.FindStringSubmatch(s)
		label, target := strings.TrimSpace(m[1]), strings.TrimSpace(m[2])
		switch {
		case label == "":
			return target
		case label == target:
			return label
		default:
			return label + " (" + target + ")"
		}
	})
	line = reAutolink.ReplaceAllString(line, "$1")
	line = reBoldStar.ReplaceAllString(line, "$1")
	line = reBoldUnderscore.ReplaceAllString(line, "$1")
	line = reStrike.ReplaceAllString(line, "$1")
	line = reItalicStar.ReplaceAllString(line, "$1")
	line = reItalicUnderscore.ReplaceAllString(line, "$1$2$3")
	line = reEscapedMarkdown.ReplaceAllString(line, "$1")
	for i := len(codes) - 1; i >= 0; i-- {
		line = strings.ReplaceAll(line, "\x00CODE"+strconv.Itoa(i)+"\x00", codes[i])
	}
	return line
}
