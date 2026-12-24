package voice

import (
	"strings"
	"unicode"
)

// What the user's words answer to "yes or no?". Plain code decides this,
// never a model: a model can be talked into a yes by a text it read. The
// rule is that every word must fit. A yes with anything added ("yes, but
// only the first one") is not a yes to what was read out.

// Verdict is what an answer means.
type Verdict string

const (
	VerdictYes     Verdict = "yes"
	VerdictNo      Verdict = "no"
	VerdictWhy     Verdict = "why"     // wants to know more first
	VerdictAgain   Verdict = "again"   // did not hear it
	VerdictLater   Verdict = "later"   // not now
	VerdictAlways  Verdict = "always"  // yes, from now on
	VerdictAll     Verdict = "all"     // yes to all that wait
	VerdictSoft    Verdict = "soft"    // "okay", "sure": polite, but no clear yes
	VerdictUnclear Verdict = "unclear" // about the question, but no answer
	VerdictOther   Verdict = "other"   // about something else
)

type words struct {
	yes, soft, no, why, again, later, always, all, filler []string
}

// English and German always count; other languages when they are set in the
// voice settings, because short words mean different things ("da", "no").
var spoken = map[string]words{
	"en": {
		yes: []string{"yes", "yeah", "yep", "yup", "yes sir", "go ahead", "do it", "do that", "allow it", "allow that", "allow", "approve", "approve it",
			"approved", "i approve", "i allow it", "you can", "you may", "you can do it", "you can do that", "go for it", "yes you can", "yes you may", "absolutely", "definitely"},
		soft: []string{"okay", "ok", "sure", "fine", "alright", "all right", "good", "that's fine", "that's okay", "that's good", "sounds good", "of course"},
		no: []string{"no", "nope", "nah", "don't", "do not", "don't do it", "don't do that", "don't allow it", "don't allow that", "don't allow", "do not allow it", "do not allow that",
			"don't approve it", "don't approve that", "do not approve", "not allowed", "stop", "cancel", "cancel it", "deny", "deny it", "reject", "reject it",
			"never", "never mind", "no way", "absolutely not", "definitely not", "forget it", "leave it"},
		why: []string{"why", "why that", "what for", "what is that", "what's that", "what is it", "what does that mean", "what does it do", "what does that do", "what happens then",
			"tell me more", "more details", "explain", "explain that", "what exactly", "how come", "why do you ask", "why do you need that", "why do you need to", "why do you want to", "why do you want that"},
		again: []string{"again", "say again", "say that again", "repeat", "repeat that", "can you repeat that", "could you repeat that", "one more time", "what", "sorry", "sorry what", "pardon",
			"what was that", "what did you say", "i didn't hear you", "i didn't catch that", "come again"},
		later: []string{"later", "not now", "not yet", "maybe later", "ask me later", "skip", "skip it", "skip that", "wait", "hold on", "one moment", "leave it for now",
			"i'll do it later", "i'll look at it later", "i'll do it on the screen", "i'll look at it", "let me look", "let me think"},
		always: []string{"always", "always allow", "always allow it", "always allow that", "every time", "from now on", "don't ask again", "don't ask me again", "stop asking"},
		all:    []string{"all", "all of them", "all of it", "to all", "to all of them", "to everything", "everything", "both", "both of them", "allow all", "approve all", "allow everything", "approve everything", "to both"},
		filler: []string{"um", "uh", "er", "hm", "please", "thanks", "thank you", "well", "oh", "so", "and", "just", "then", "this one", "it"},
	},
	"de": {
		yes: []string{"ja", "jawohl", "jep", "jo", "ja bitte", "mach das", "mach es", "mach mal", "erlauben", "erlaube es", "erlaub es", "erlaubt", "genehmigt", "du darfst", "darfst du",
			"ja darfst du", "ja mach das", "ja mach", "leg los", "ja klar", "auf jeden fall", "tu das", "tu es"},
		soft: []string{"klar", "gut", "in ordnung", "passt", "gerne", "gern", "natürlich", "okay", "ok"},
		no: []string{"nein", "nee", "nö", "ne", "nicht", "lass es", "lass das", "nicht erlauben", "erlaube das nicht", "erlaub das nicht", "nicht erlaubt", "mach das nicht", "mach es nicht", "tu das nicht", "auf keinen fall", "abbrechen", "ablehnen",
			"abgelehnt", "niemals", "bloß nicht", "vergiss es", "stopp"},
		why: []string{"warum", "wieso", "weshalb", "wofür", "wozu", "was ist das", "was heißt das", "was macht das", "was genau", "erklär das", "erklär mir das", "warum fragst du",
			"warum brauchst du das", "mehr details"},
		again:  []string{"nochmal", "noch mal", "noch einmal", "bitte nochmal", "wie bitte", "was", "wiederhole das", "wiederholen", "was hast du gesagt", "sag das nochmal", "sag das noch mal", "kannst du das wiederholen"},
		later:  []string{"später", "jetzt nicht", "noch nicht", "nicht jetzt", "warte", "warte mal", "moment", "einen moment", "überspringen", "ich schau es mir an", "ich schaue es mir an", "frag später"},
		always: []string{"immer", "immer erlauben", "ab jetzt immer", "jedes mal", "frag nicht mehr", "frag nicht nochmal", "ab jetzt"},
		all:    []string{"alle", "alles", "zu allem", "zu allen", "beide", "beides", "alle erlauben", "alles erlauben", "erlaube alles", "erlaube alle"},
		filler: []string{"ähm", "äh", "hm", "bitte", "danke", "na", "also", "und", "dann", "mal", "das"},
	},
	"fr": {
		yes:  []string{"oui", "ouais", "vas-y", "vas y", "allez-y", "d'accord oui", "fais-le", "fais le", "autorise", "oui vas-y", "tu peux"},
		soft: []string{"d'accord", "bien sûr", "ça marche"}, no: []string{"non", "ne fais pas ça", "arrête", "annule", "surtout pas", "jamais"},
		why: []string{"pourquoi", "c'est quoi", "explique"}, again: []string{"répète", "encore une fois", "pardon", "quoi"}, later: []string{"plus tard", "pas maintenant", "attends"},
		always: []string{"toujours"}, all: []string{"tous", "tout", "toutes", "à tout"}, filler: []string{"euh", "s'il te plaît", "merci", "alors"},
	},
	"es": {
		yes: []string{"sí", "si", "adelante", "hazlo", "permítelo", "apruébalo", "puedes"}, soft: []string{"vale", "claro", "bueno", "de acuerdo"},
		no: []string{"no", "no lo hagas", "cancela", "para", "nunca", "jamás"}, why: []string{"por qué", "para qué", "qué es eso", "explícame"},
		again: []string{"otra vez", "repite", "cómo", "perdón", "qué"}, later: []string{"luego", "más tarde", "ahora no", "espera"},
		always: []string{"siempre"}, all: []string{"todos", "todo", "todas", "a todo"}, filler: []string{"eh", "por favor", "gracias", "pues"},
	},
	"it": {
		yes: []string{"sì", "si", "vai", "fallo", "procedi", "puoi", "approva"}, soft: []string{"va bene", "certo", "d'accordo"},
		no: []string{"no", "non farlo", "annulla", "mai", "fermati"}, why: []string{"perché", "cos'è", "spiegami"}, again: []string{"ripeti", "di nuovo", "come", "scusa"},
		later: []string{"dopo", "più tardi", "non ora", "aspetta"}, always: []string{"sempre"}, all: []string{"tutti", "tutto", "tutte", "a tutto"}, filler: []string{"ehm", "per favore", "grazie"},
	},
	"nl": {
		yes: []string{"ja", "jawel", "doe maar", "doe het", "ga je gang", "sta toe", "toestaan", "dat mag", "je mag"}, soft: []string{"goed", "prima", "oké", "is goed"},
		no: []string{"nee", "niet doen", "doe het niet", "stop", "annuleer", "nooit"}, why: []string{"waarom", "wat is dat", "leg uit"}, again: []string{"nog een keer", "herhaal", "sorry", "wat"},
		later: []string{"later", "niet nu", "wacht"}, always: []string{"altijd"}, all: []string{"alles", "allemaal", "allebei"}, filler: []string{"eh", "alsjeblieft", "graag", "dank je"},
	},
	"pt": {
		yes: []string{"sim", "pode", "pode fazer", "vai em frente", "faz isso", "aprovo", "autorizo"}, soft: []string{"claro", "tudo bem", "está bem", "tá bom"},
		no: []string{"não", "não faças isso", "não faça isso", "cancela", "nunca", "para"}, why: []string{"porquê", "por quê", "por que", "para quê", "explica"},
		again: []string{"outra vez", "de novo", "repete", "desculpa", "como"}, later: []string{"depois", "mais tarde", "agora não", "espera"},
		always: []string{"sempre"}, all: []string{"todos", "tudo", "todas", "a tudo"}, filler: []string{"hum", "por favor", "obrigado", "obrigada"},
	},
	"pl": {
		yes: []string{"tak", "zrób to", "możesz", "śmiało", "zgadzam się", "pozwalam"}, soft: []string{"dobrze", "jasne", "okej", "w porządku"},
		no: []string{"nie", "nie rób tego", "anuluj", "nigdy", "przestań"}, why: []string{"dlaczego", "czemu", "po co", "co to jest", "wyjaśnij"},
		again: []string{"jeszcze raz", "powtórz", "słucham", "co"}, later: []string{"później", "nie teraz", "poczekaj"},
		always: []string{"zawsze"}, all: []string{"wszystko", "wszystkie", "oba"}, filler: []string{"proszę", "dziękuję", "no"},
	},
}

// tokens splits spoken text into lower-case words. Apostrophes and hyphens
// inside a word stay.
func tokens(text string) []string {
	text = strings.NewReplacer("’", "'", "‘", "'", "`", "'").Replace(strings.ToLower(text))
	fs := strings.FieldsFunc(text, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.Is(unicode.Mn, r) && r != '\'' && r != '-'
	})
	out := fs[:0]
	for _, f := range fs {
		if f = strings.Trim(f, "'-"); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// Classify reads an answer. lang is the language of the voice settings
// ("" = detected), names are what the bot is called.
func Classify(text, lang string, names ...string) Verdict {
	ws := tokens(text)
	if len(ws) == 0 {
		return VerdictUnclear
	}
	langs := []words{spoken["en"], spoken["de"]}
	if base, _, _ := strings.Cut(strings.ToLower(lang), "-"); base != "" && base != "en" && base != "de" {
		// Only that language and its own meanings: "no" is Polish for "well".
		if w, ok := spoken[base]; ok {
			langs = []words{w, {yes: []string{"yes"}, soft: []string{"okay", "ok"}}}
			if base != "pl" {
				langs[1].no = []string{"no"}
			}
		}
	}
	type phrase struct {
		toks []string
		kind Verdict
	}
	const filler, soft = Verdict("filler"), VerdictSoft
	var all []phrase
	add := func(kind Verdict, list []string) {
		for _, p := range list {
			if t := tokens(p); len(t) > 0 {
				all = append(all, phrase{t, kind})
			}
		}
	}
	for _, l := range langs {
		add(VerdictYes, l.yes)
		add(VerdictNo, l.no)
		add(VerdictWhy, l.why)
		add(VerdictAgain, l.again)
		add(VerdictLater, l.later)
		add(VerdictAlways, l.always)
		add(VerdictAll, l.all)
		add(soft, l.soft)
		add(filler, l.filler)
	}
	add(filler, names)

	// Cut the words into known phrases, the longest first.
	found := map[Verdict]int{}
	unknown, first := 0, Verdict("")
	for i := 0; i < len(ws); {
		best, n := Verdict(""), 0
		for _, p := range all {
			if len(p.toks) > n && len(p.toks) <= len(ws)-i && equal(ws[i:i+len(p.toks)], p.toks) {
				best, n = p.kind, len(p.toks)
			}
		}
		if n == 0 {
			unknown++
			i++
			if first == "" {
				first = VerdictOther
			}
			continue
		}
		found[best]++
		if first == "" && best != filler {
			first = best
		}
		i += n
	}
	asks := strings.Contains(text, "?")
	only := func(ok ...Verdict) bool { // nothing but these, soft words and fillers
		rest := unknown
		for k, n := range found {
			if k != filler && k != soft && !contains(ok, k) {
				rest += n
			}
		}
		return rest == 0
	}
	switch {
	case found[VerdictYes] > 0 && only(VerdictYes) && !asks:
		return VerdictYes
	case (found[VerdictAll] > 0) && only(VerdictAll, VerdictYes, VerdictAlways) && !asks:
		return VerdictAll
	case found[VerdictAlways] > 0 && only(VerdictAlways, VerdictYes) && !asks:
		return VerdictAlways
	case found[soft] > 0 && only() && !asks:
		return VerdictSoft
	case found[VerdictLater] > 0 && only(VerdictLater, VerdictNo):
		return VerdictLater
	case found[VerdictNo] > 0 && found[VerdictYes] == 0 && !asks && (only(VerdictNo) || first == VerdictNo && !hedged(ws)):
		return VerdictNo // "no, move them instead" is a no with a note
	case found[VerdictWhy] > 0 && only(VerdictWhy, VerdictAgain):
		return VerdictWhy
	case found[VerdictAgain] > 0 && only(VerdictAgain):
		return VerdictAgain
	case first == VerdictWhy && len(ws) <= 8:
		return VerdictWhy
	case found[VerdictYes]+found[VerdictNo]+found[VerdictAll]+found[VerdictAlways]+found[soft] > 0 && len(ws) <= 12, len(ws) <= 2:
		return VerdictUnclear
	}
	return VerdictOther
}

// hedged finds the sentences that start like a no and are none.
func hedged(ws []string) bool {
	s := " " + strings.Join(ws, " ") + " "
	for _, h := range []string{" no idea ", " no problem ", " no worries ", " don't know ", " do not know ", " not sure ", " don't mind ", " don't care ", " no wait ", " don't worry ",
		" nicht sicher ", " weiß nicht ", " kein problem ", " nicht so ", " nicht schlecht "} {
		if strings.Contains(s, h) {
			return true
		}
	}
	return false
}

func equal(a, b []string) bool {
	for i := range b {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func contains(list []Verdict, v Verdict) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
