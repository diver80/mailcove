package mailengine

import "strings"

// The search index takes accents off letters by itself (ü, č, ễ). These letters have no accent in
// Unicode's eyes, so they are spelled out here, in the index and in queries alike: "Lodz" finds
// "Łódź", "Strasse" finds "Straße".
var searchFolder = strings.NewReplacer(
	"ß", "ss", "ẞ", "ss", "ø", "o", "Ø", "o", "ł", "l", "Ł", "l", "đ", "d", "Đ", "d", "ð", "d", "Ð", "d",
	"æ", "ae", "Æ", "ae", "ǽ", "ae", "Ǽ", "ae", "œ", "oe", "Œ", "oe", "þ", "th", "Þ", "th", "ħ", "h", "Ħ", "h", "ŧ", "t", "Ŧ", "t", "ı", "i",
)

func foldSearch(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return searchFolder.Replace(s)
		}
	}
	return s
}

const createFTS = `CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(
			id UNINDEXED,
			subject,
			from_addr,
			to_text,
			body_text,
			tokenize = 'unicode61 remove_diacritics 2'
		);`
