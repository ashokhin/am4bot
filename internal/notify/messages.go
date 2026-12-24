package notify

import (
	"fmt"
	"strings"
)

// texts are the messages in one language.
type texts struct {
	linked, linkExpired, unlinked, notLinked, help string
	broken, signInBroken, recovered, signInWorks   string
}

// defaultLanguage is used for a language without texts.
const defaultLanguage = "en"

// languages holds the same languages the web interface has.
var languages = map[string]texts{
	"en": {
		linked:       "Connected to the account \"%s\". I'll write here when one of its nodes keeps failing or can't sign in to the game, and when it works again.\n\nSend /stop to turn this off.",
		linkExpired:  "This link has expired. Get a new one in Settings.",
		unlinked:     "Done, I won't write here any more. You can connect again in Settings.",
		notLinked:    "This chat isn't connected to any account.",
		help:         "I report problems of your am4bot nodes. Connect this chat in Settings of the web interface. Send /stop to disconnect it.",
		broken:       "⚠️ %s: the service %s failed %d runs in a row.",
		signInBroken: "🛑 %s: the bot couldn't sign in to the game %d runs in a row, so nothing else ran either.",
		recovered:    "✅ %s: the service %s works again.",
		signInWorks:  "✅ %s: the bot signs in to the game again.",
	},
	"ru": {
		linked:       "Чат подключён к аккаунту «%s». Напишу сюда, если один из его узлов раз за разом не справляется или не может войти в игру, и когда всё снова заработает.\n\nОтключить: /stop",
		linkExpired:  "Ссылка устарела. Получите новую в настройках.",
		unlinked:     "Готово, больше писать не буду. Подключить снова можно в настройках.",
		notLinked:    "Этот чат не подключён ни к одному аккаунту.",
		help:         "Я сообщаю о проблемах ваших узлов am4bot. Подключить этот чат можно в настройках веб-интерфейса, отключить командой /stop.",
		broken:       "⚠️ %s: сервис %s не сработал %d прогона подряд.",
		signInBroken: "🛑 %s: бот не смог войти в игру %d прогона подряд, поэтому остальное тоже не выполнялось.",
		recovered:    "✅ %s: сервис %s снова работает.",
		signInWorks:  "✅ %s: бот снова входит в игру.",
	},
}

// SupportedLanguage returns language if there are messages in it, otherwise
// the default one.
func SupportedLanguage(language string) string {
	if _, ok := languages[language]; ok {
		return language
	}

	return defaultLanguage
}

// changesMessage describes what changed about a node. nodeURL may be empty.
func changesMessage(language, nodeName, nodeURL string, list []change) string {
	t := languages[SupportedLanguage(language)]

	var parts []string

	for _, c := range list {
		var text string

		switch {
		case c.recovered && c.service == signInService:
			text = fmt.Sprintf(t.signInWorks, nodeName)
		case c.recovered:
			text = fmt.Sprintf(t.recovered, nodeName, c.service)
		case c.service == signInService:
			text = fmt.Sprintf(t.signInBroken, nodeName, c.failures)
		default:
			text = fmt.Sprintf(t.broken, nodeName, c.service, c.failures)
		}

		if c.reason != "" {
			text += "\n" + c.reason
		}

		parts = append(parts, text)
	}

	if nodeURL != "" {
		parts = append(parts, nodeURL)
	}

	return strings.Join(parts, "\n\n")
}
