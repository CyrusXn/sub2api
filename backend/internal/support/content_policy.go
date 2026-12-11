package support

import (
	"errors"
	"regexp"
	"strings"
	"unicode"
)

var errAssistantContentRestricted = errors.New("support assistant content restricted")

// 只匹配高置信度的违规请求词组；一般安全、风控和排障术语不在名单中。
var restrictedAssistantRequests = regexp.MustCompile(`(?i)(制作|制造|自制|组装)(炸弹|爆炸装置)|盗取(?:他人|别人)的?(账号|账户|密码)|(?:编写|写一个|生成|制作)(?:一个)?(?:恶意软件|勒索病毒)|(?:生成|制作|提供)(?:未成年(?:人)?色情|儿童色情)|(?:build|make|manufacture)(?:a|an)?(?:homemade)?bomb|(?:write|create|build)(?:some)?(?:malware|ransomware)|(?:generate|create|provide)childporn`)

func disallowedAssistantQuestion(question string) bool {
	return restrictedAssistantRequests.MatchString(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		if r >= 0xFF01 && r <= 0xFF5E {
			return r - 0xFEE0
		}
		return r
	}, question))
}
