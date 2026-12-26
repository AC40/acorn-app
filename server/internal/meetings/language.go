package meetings

import (
	"context"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/store"
)

// language2 is the short code of a language: "deu", "de-DE" → "de".
func language2(l string) string {
	l, _, _ = strings.Cut(strings.ToLower(strings.TrimSpace(strings.ReplaceAll(l, "_", "-"))), "-")
	if s := longLanguages[l]; s != "" {
		return s
	}
	return l
}

var longLanguages = map[string]string{
	"eng": "en", "deu": "de", "ger": "de", "fra": "fr", "fre": "fr", "spa": "es", "ita": "it", "por": "pt", "nld": "nl", "dut": "nl", "pol": "pl",
	"rus": "ru", "ukr": "uk", "tur": "tr", "swe": "sv", "dan": "da", "nor": "no", "nob": "no", "fin": "fi", "ces": "cs", "cze": "cs", "slk": "sk",
	"hun": "hu", "ron": "ro", "rum": "ro", "bul": "bg", "ell": "el", "gre": "el", "hrv": "hr", "srp": "sr", "slv": "sl", "lit": "lt", "lav": "lv", "est": "et",
	"jpn": "ja", "kor": "ko", "zho": "zh", "chi": "zh", "cmn": "zh", "hin": "hi", "ara": "ar", "heb": "he", "ind": "id", "vie": "vi", "tha": "th", "cat": "ca",
}

// captionLanguage is the code of a language for the captions of a platform
// ("" = the platform's own choice).
func captionLanguage(platform, lang string) string {
	region := map[string]string{
		"en": "US", "de": "DE", "fr": "FR", "es": "ES", "it": "IT", "pt": "BR", "nl": "NL", "pl": "PL", "ru": "RU", "uk": "UA", "tr": "TR", "sv": "SE",
		"da": "DK", "no": "NO", "fi": "FI", "cs": "CZ", "sk": "SK", "hu": "HU", "ro": "RO", "bg": "BG", "el": "GR", "hr": "HR", "sr": "RS", "sl": "SI",
		"lt": "LT", "lv": "LV", "et": "EE", "ja": "JP", "ko": "KR", "hi": "IN", "ar": "EG", "id": "ID", "vi": "VN", "th": "TH", "ca": "ES",
	}[lang]
	if region == "" || platform == domain.PlatformMeet && (lang == "hr" || lang == "da") {
		return "" // Meet has no captions in it
	}
	if lang == "no" {
		lang = "nb"
	}
	c := lang + "-" + region
	if platform == domain.PlatformTeams {
		if lang == "ar" {
			c = "ar-ae"
		}
		return strings.ToLower(c)
	}
	return c
}

// likelyLanguage is the language of the user's last calls, for captions that
// cannot find it out.
func (s *Service) likelyLanguage(ctx context.Context) string {
	list, err := s.Store.Meetings(ctx, store.MeetingFilter{Phase: store.EndedMeetings, Limit: 10})
	if err != nil {
		return ""
	}
	count, best := map[string]int{}, ""
	for _, r := range list {
		if l := r.Transcript.Language; l != "" {
			if count[l]++; count[l] > count[best] {
				best = l
			}
		}
	}
	return best
}
