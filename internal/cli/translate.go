package cli

import (
	"regexp"
	"strings"
)

// Сообщения pflag и cobra — на английском. Распространённые приводим к русскому,
// остальные оставляем как есть (текст ошибки значения pflag содержит детали).

var (
	reUnknownFlag      = regexp.MustCompile(`^unknown flag: (.+)$`)
	reUnknownShorthand = regexp.MustCompile(`^unknown shorthand flag: '(.+)' in (.+)$`)
	reNeedsArg         = regexp.MustCompile(`^flag needs an argument: (.+)$`)
	reInvalidArg       = regexp.MustCompile(`^invalid argument "(.*)" for "(.+)" flag: (.+)$`)
	reExactArgs        = regexp.MustCompile(`^accepts (\d+) arg\(s\), received (\d+)$`)
	reMaxArgs          = regexp.MustCompile(`^accepts at most (\d+) arg\(s\), received (\d+)$`)
	reMinArgs          = regexp.MustCompile(`^requires at least (\d+) arg\(s\), only received (\d+)$`)
)

func translateFlagError(msg string) string {
	switch {
	case reUnknownFlag.MatchString(msg):
		return "неизвестный флаг: " + reUnknownFlag.FindStringSubmatch(msg)[1]
	case reUnknownShorthand.MatchString(msg):
		m := reUnknownShorthand.FindStringSubmatch(msg)

		if m[2] == "-"+m[1] {
			return "неизвестный флаг: " + m[2]
		}

		return "неизвестный флаг: -" + m[1] + " (в " + m[2] + ")"
	case reNeedsArg.MatchString(msg):
		return "флаг требует значения: " + reNeedsArg.FindStringSubmatch(msg)[1]
	case reInvalidArg.MatchString(msg):
		m := reInvalidArg.FindStringSubmatch(msg)

		return "неверное значение " + quote(m[1]) + " для флага " + strings.Trim(m[2], `"`) + ": " + m[3]
	}

	return msg
}

func translateArgsError(msg string) string {
	switch {
	case reExactArgs.MatchString(msg):
		m := reExactArgs.FindStringSubmatch(msg)

		return "нужно аргументов: " + m[1] + ", получено: " + m[2]
	case reMaxArgs.MatchString(msg):
		m := reMaxArgs.FindStringSubmatch(msg)

		return "не больше аргументов: " + m[1] + ", получено: " + m[2]
	case reMinArgs.MatchString(msg):
		m := reMinArgs.FindStringSubmatch(msg)

		return "нужно аргументов не меньше " + m[1] + ", получено: " + m[2]
	}

	return msg
}

func quote(s string) string { return `"` + s + `"` }
