#!/usr/bin/env python3
"""The texts of the apps and their translations (docs/TRANSLATING.md).

  apple/Tools/texts.py                check: every text has an entry and every entry its translations
  apple/Tools/texts.py add            write entries for the new texts, take out the unused ones
  apple/Tools/texts.py todo de        print what has no German yet, as JSON
  apple/Tools/texts.py fill de FILE   put the translations of such a JSON file into the catalogs
  apple/Tools/texts.py wrap FILE…     write String(localized: …) around the forgotten texts of Swift files
  apple/Tools/texts.py compiled DIR   take over the keys that the Swift compiler wrote (*.stringsdata); build both apps first

It reads the Swift files itself, so it needs no Mac. A text counts as looked up
when it stands in String(localized:), in a place that SwiftUI or App Intents
look up (Text("…"), Button("…")), or is given to a LocalizedStringKey or
LocalizedStringResource. Every other literal that reads like a text is
"forgotten", unless texts-english.txt says that it stays English.

The English text is the key. Where one English word needs two translations, the
key says which one: String(localized: "Memory (RAM)", defaultValue: "Memory").
"""
import fnmatch
import json
import re
import sys
from pathlib import Path

APPLE = Path(__file__).resolve().parent.parent
SOURCES = ["AcornKit/Sources", "AcornModules/Sources", "Apps"]
CATALOGS = APPLE / "Apps/Texts"
MAIN, PLIST, PHRASES = (CATALOGS / f"{n}.xcstrings" for n in ("Localizable", "InfoPlist", "AppShortcuts"))
ENGLISH = APPLE / "Tools/texts-english.txt"

# MARK: Reading Swift

ESCAPES = {"n": "\n", "t": "\t", "r": "\r", "0": "\0"}
CLOSES = {"(": ")", "[": "]", "{": "}"}
JOIN = "\ue000"  # a line of a long literal that goes on in the next one


class Literal:
    """A string literal: its parts (texts, and code in interpolations) and the brackets around it."""

    def __init__(self, src, start, end, parts, around):
        self.src, self.start, self.end, self.parts, self.around = src, start, end, parts, around
        self.line = src.count("\n", 0, start) + 1
        self.english = None  # the defaultValue, when the key is not the English text itself

    @property
    def filled(self):
        return any(isinstance(p, tuple) for p in self.parts)

    @property
    def words(self):
        return " ".join(p for p in self.parts if isinstance(p, str))

    @property
    def key(self):
        """As the catalog writes it, with %@ or %lld (a good guess) for the interpolations."""
        if not self.filled:
            return "".join(self.parts)
        return "".join(p.replace("%", "%%") if isinstance(p, str) else placeholder(p[0]) for p in self.parts)


def placeholder(code):
    code = code.strip()
    if m := re.search(r'\bspecifier:\s*"(%[^"]+)"', code):
        return m[1]
    if re.match(r"\\\.\$(\w+)$", code):
        return "${%s}" % code[3:]
    if code == ".applicationName":
        return "${applicationName}"
    number = r"(Int\(.*\)|(\w+[.?!]*\.)*(count|\w+Count|minutes|days|hours|seconds)|[nmhs]|\d+|(max|min)\([^\"]*\))"
    return "%lld" if re.fullmatch(rf"{number}(\s*[-+*/%]\s*{number})*", code) else "%@"


def literals(src, name=""):
    found = []

    def fail(what, i):
        raise SyntaxError(f"{name}:{src.count(chr(10), 0, i) + 1}: {what}")

    def comment(i):
        if src.startswith("//", i):
            end = src.find("\n", i)
            return len(src) if end < 0 else end
        depth = 0
        while i < len(src):
            if src.startswith("/*", i):
                depth, i = depth + 1, i + 2
            elif src.startswith("*/", i):
                depth, i = depth - 1, i + 2
                if not depth:
                    return i
            else:
                i += 1
        return i

    def string(i, around):
        start = i
        while src[i] == "#":
            i += 1
        hashes, quote = "#" * (i - start), '"""' if src.startswith('"""', i) else '"'
        i += len(quote)
        end, escape, parts, text = quote + hashes, "\\" + hashes, [], ""
        while not src.startswith(end, i):
            if i >= len(src):
                fail("a string without an end", start)
            if not src.startswith(escape, i):
                text, i = text + src[i], i + 1
                continue
            i += len(escape)
            c = src[i]
            if c == "(":
                close = code(i + 1, ")", around + [("\\(", i)])
                parts += [text, (src[i + 1:close],)] if text else [(src[i + 1:close],)]
                text, i = "", close + 1
            elif c == "u":
                close = src.index("}", i)
                text, i = text + chr(int(src[i + 2:close], 16)), close + 1
            elif c.isspace():
                text, i = text + JOIN, src.index("\n", i) + 1
            else:
                text, i = text + ESCAPES.get(c, c), i + 1
        parts += [text] if text else []
        if quote == '"""' and parts:
            indent = src[src.rfind("\n", 0, i) + 1:i]
            if isinstance(parts[0], str):
                parts[0] = "\n" + parts[0].removeprefix("\n").removeprefix(indent) if parts[0].startswith("\n") else parts[0]
                parts[0] = parts[0][1:] if parts[0].startswith("\n") else parts[0]
            parts = [p.replace("\n" + indent, "\n").replace(JOIN + indent, "").replace(JOIN, "") if isinstance(p, str) else p for p in parts]
            if isinstance(parts[-1], str):
                parts[-1] = re.sub(r"\n[ \t]*$", "", parts[-1])
            parts = [p for p in parts if p]
        i += len(end)
        found.append(Literal(src, start, i, parts, around))
        return i

    def code(i, until, around):
        while i < len(src):
            c = src[i]
            if src.startswith(("//", "/*"), i):
                i = comment(i)
            elif c == '"' or c == "#" and re.match(r'#+"', src[i:i + 5]):
                i = string(i, around)
            elif src.startswith("#/", i):
                i = src.index("/#", i) + 2
            elif c == "/" and re.search(r"[(,=:]\s*$", src[max(0, i - 4):i]) and (m := re.compile(r"/(\\.|[^/\n\\ ])(\\.|[^/\n\\])*/").match(src, i)):
                i = m.end()
            elif c in CLOSES:
                i = code(i + 1, CLOSES[c], around + [(c, i)]) + 1
            elif c in ")]}":
                if c != until:
                    fail(f"{c} without its other half", i)
                return i
            else:
                i += 1
        if until:
            fail(f"no {until}", i)
        return i

    code(0, None, [])
    return sorted(found, key=lambda x: x.start)


# MARK: What a literal is for

# What looks its first argument up, and the names of other arguments that are looked up.
LOOKS_UP = {
    "Text Button Label Toggle Picker Section Menu Link LabeledContent DatePicker Stepper NavigationLink ContentUnavailableView ProgressView ColorPicker Tab TabSection Gauge "
    "Window WindowGroup GroupBox DisclosureGroup ShareLink CommandMenu ControlWidgetButton ControlWidgetToggle IntentDescription Summary LocalizedStringKey LocalizedStringResource "
    "IntentDialog .help .accessibilityLabel .accessibilityHint .accessibilityValue .accessibilityAction .navigationTitle .navigationSubtitle .confirmationDialog .alert .badge "
    ".configurationDisplayName .description .displayName .controlWidgetActionHint .value .needsValueError .needsToContinueInForegroundError continueInForeground": "_",
    "TextField SecureField": "_ prompt",
    ".searchable": "prompt",
    ".accessibilityAction": "named",
    "@Parameter": "title description requestValueDialog",
    "@Property": "title",
    "IntentDescription": "_ categoryName resultValueName",
    "TypeDisplayRepresentation": "name numericFormat",
    "DisplayRepresentation": "title subtitle",
    "AppShortcut": "shortTitle",
    ".result": "dialog",
    "String String.init AttributedString": "localized",
}
# An argument without a name counts by its place: 0 is the first.
LOOKS_UP = {(f, 0 if a == "_" else a) for names, args in LOOKS_UP.items() for f in names.split() for a in args.split()}
# Names of arguments and functions that never show their text.
SILENT = set(
    "systemName systemImage icon symbol id identifier code forKey forHTTPHeaderField language path scheme named contentType mime hex separator of with table format anchor key withExtension ofType "
    "forInfoDictionaryKey category subsystem withName forResource fileURLWithPath mimeType using subdirectory withBundleIdentifier specifier".split())
SILENT_CALLS = set(
    "Image .accessibilityIdentifier request send makeRequest URLQueryItem hasPrefix hasSuffix @AppStorage AppStorage @SceneStorage SymbolTile IconTile Color Locale URL Logger Data "
    "NSRegularExpression Regex KeyCombo id fatalError precondition preconditionFailure assert assertionFailure print NSLog appendingPathComponent appending setValue addValue value "
    "UserDefaults replacingOccurrences evaluateJavaScript callAsyncJavaScript stage.call has beginActivity NSUserActivity regularExpression contains components info error debug notice warning fault Selector".split())
SILENT_CALLS -= {"error", "notice", "info", "contains", "value"}


def argument(x):
    """(function, name of the argument or its place if it has none, its whole code) for the innermost bracket."""
    if not x.around:
        return "", "", ""
    kind, at = x.around[-1]
    if kind == "{":
        return "{", "", ""
    called = re.search(r"([@.#]?[A-Za-z_][\w.?!]*)(<[^()<>]*>)?\s*$", x.src[max(0, at - 100):at])
    called = called[1] if called and kind == "(" else kind
    # The commas and quotes in other literals and brackets do not count.
    spans = [(y.start, y.end) for y in x.near if at < y.start and y.around[:len(x.around)] == x.around and len(y.around) == len(x.around)]
    first, last, depth, i, before = at + 1, None, 0, at + 1, 0
    while i < len(x.src):
        if skip := next((e for s, e in spans if s == i), None):
            i = skip
            continue
        c = x.src[i]
        if c in "([{":
            depth += 1
        elif c in ")]}":
            if not depth:
                last = i
                break
            depth -= 1
        elif c == "," and not depth:
            if i > x.start:
                last = i
                break
            first, before = i + 1, before + 1
        i += 1
    whole = x.src[first:last]
    name = re.match(r"\s*([A-Za-z_]\w*)\s*:(?!:)", whole)
    return called, name[1] if name else before, whole[name.end():] if name else whole


def branches(code):
    """The parts of `a ? "x" : "y"` that can be the value."""
    plain = list(code)
    for x in literals(code):  # Brackets and colons in texts are no code.
        plain[x.start:x.end] = '"' * (x.end - x.start)
    depth, parts, begin, marks = 0, [], 0, []
    for i, c in enumerate(plain):
        if c in "([{":
            depth += 1
        elif c in ")]}":
            depth -= 1
        elif not depth and re.match(r"\s\?\s|\s:\s", "".join(plain[i - 1:i + 2])):
            marks.append((i, c))
    for i, c in marks:
        if c == ":":
            parts.append(code[begin:i])
        begin = i + 1
    return parts + [code[begin:]]


def reads_like_text(x):
    """A sentence or a title, not a name in code: "Try again", "Bots"; not "bot-id", "GET"."""
    w = x.words.strip()
    if x.filled and "“" in w:  # Every language has its own quotes.
        return True
    if not re.search(r"[A-Za-z]{2}", w) or re.match(r"https?:|/|#|x-apple|<|\{|com\.|org\.", w):
        return False
    if x.filled and re.fullmatch(r"[a-z]*[a-z]( [a-z]+)*", w) or " & " in w:
        return True
    # "1 file", "For 1 Hour", "Working · %lld steps"
    if re.search(r"(^|[\s·(,])\d+ [A-Za-z]{2,}", w) or x.filled and " " in x.key.strip() and re.search(r"(^| |[(,·])[A-Za-z][a-z]{2,}", x.words):
        return True
    return bool(re.search(r"[A-Za-z][,.!?:…’')]* +[(“‘\"]?[A-Za-z]", w) or re.fullmatch(r"(\W|\d)*[A-Z][a-z][\w’'-]*\W*", w)) and not re.fullmatch(r"([a-z]+[A-Z]\w*|[a-z._-]+)", w)


class Sources:
    def __init__(self, root=APPLE):
        self.files = {}
        for top in SOURCES:
            for f in sorted((root / top).rglob("*.swift")):
                self.files[str(f.relative_to(root)).replace("/Sources/", "/")] = f
        self.texts = {n: f.read_text() for n, f in self.files.items()}
        self.looks_up, self.own = set(LOOKS_UP), {}
        for name, text in self.texts.items():
            self.own[name] = set()
            self.learn(text, self.own[name])

    def learn(self, text, own):
        """Functions and types of our own that take a LocalizedStringKey or a LocalizedStringResource."""

        def arguments(code):
            code = code.replace("->", "  ")
            while re.search(inner := r"[(<\[][^()<>\[\]]*[)>\]]", code):
                code = re.sub(inner, "", code)
            for place, a in enumerate(code.split(",")):
                if m := re.match(r"\s*(?:@\w+ )?(_|\w+)(?:\s+\w+)?\s*:\s*Localized(?:StringKey|StringResource)\b", a):
                    yield place if m[1] == "_" else m[1]

        for m in re.finditer(r"\n( *)([\w@() ]*)\bfunc\s+(\w+)(?:<[^>]*>)?\(([^{\n]*)", text):
            # A private function, or one inside another, counts only in its own file.
            known = own if "private" in m[2] or len(m[1]) > 4 else self.looks_up
            for a in arguments(m[4]):
                known |= {(m[3], a), ("." + m[3], a)}
        for m in re.finditer(r"\b(?:struct|class)\s+(\w+)", text):
            depth, i = 0, text.find("{", m.end())
            begin = i
            while i < len(text):
                depth += {"{": 1, "}": -1}.get(text[i], 0)
                i += 1
                if not depth:
                    break
            body = text[begin:i]
            for a in re.finditer(r"\n    (?:public )?(?:var|let)\s+(\w+)\s*:\s*Localized(?:StringKey|StringResource)\b\??\s*(?:=[^\n]*)?\n", body):
                self.looks_up.add((m[1], a[1]))
            for init in re.finditer(r"\n    (?:public )?init\(([^{\n]*)", body):
                self.looks_up |= {(m[1], a) for a in arguments(init[1])}

    def read(self, name):
        found = literals(self.texts[name], name)
        for x in found:
            x.file, x.near = name, found
            x.call, x.argument, x.whole = argument(x)
        for key, x in zip(found, found[1:]):
            if x.argument == "defaultValue":
                key.english = x.key
        return found

    @staticmethod
    def at(x, around):
        """The literal as if it stood directly in an outer bracket."""
        y = Literal(x.src, x.start, x.end, x.parts, around)
        y.near = x.near
        return y

    def kind(self, x):
        """looked up, phrase (Siri), forgotten, or None for what is no text."""
        before, after = x.src[max(0, x.start - 400):x.start], x.src[x.end:x.end + 300]
        looks_up = self.looks_up | self.own[x.file]
        if after.split("\n")[0].endswith("// stays English") or x.argument == "defaultValue":
            return None
        if x.call == "[" and re.search(r"phrases:\s*\[[^\]]*$", before):
            return "phrase"
        if x.call == "[" and re.search(r"searchKeywords:\s*\[[^\]]*$", before):
            return "looked up"
        if x.argument in SILENT and (x.call, x.argument) not in looks_up or x.call.rsplit(".", 1)[-1] in SILENT_CALLS or x.call in SILENT_CALLS:
            return None
        if re.search(r"\bcase\s+(\"[^\"]*\",\s*)*$|\bcase [^\n:()]*\w = $|[!=]=\s*$", before) or re.match(r"\s*[!=]=", after):
            return None
        last = x.call.rsplit(".", 1)[-1]
        names = {x.call, "." + last if "." in x.call else x.call}
        if any((n, x.argument) in looks_up for n in names):
            return "looked up" if all(re.fullmatch(r'\s*(#*"[\s\S]*"#*|nil)\s*', b) for b in branches(x.whole)) else "forgotten"
        # let title: LocalizedStringResource = "…", and the cases of such a property.
        if re.search(r":\s*(Localized(StringKey|StringResource)\??|TypeDisplayRepresentation)\s*=\s*$|: DisplayRepresentation\] = \[[^\]]*$", before) or re.match(r" as Localized(StringKey|StringResource)\b", after):
            return "looked up"
        # .accessibilityHint(name.map { "Open \($0)" } ?? "")
        if x.call == "{" and re.search(r"\.map\s*$", x.src[:x.around[-1][1]]) and re.match(r'\s*\}\s*\?\?\s*"', after):
            outer = argument(self.at(x, x.around[:-1]))
            return "looked up" if outer[:2] in looks_up else "forgotten"
        for _, at in [a for a in x.around if a[0] == "{"][-2:]:
            if re.search(r"(:|->)\s*Localized(StringKey|StringResource)\??\s*$", x.src[max(0, at - 80):at]) and x.call == "{":
                return "looked up"
        return "forgotten"


def stays_english(rule, key, kind):
    """A rule that ends with … is the start of a long text. … alone: all texts that are not looked up yet."""
    return kind == "forgotten" if rule == "…" else rule == key or len(rule) > 9 and rule.endswith("…") and key.startswith(rule[:-1])


# What has a letter or a quote is a text; "%@ · %@" is the same in every language.
TEXT = r"[^\W\d_]|“"
PLACEHOLDER = r"%(?:\d+\$)?(?:@|l{0,2}[dufx]|\.\d+l?f|arg)"


def loose(key):
    """A key without the types of its placeholders, which only the compiler knows for sure."""
    return re.sub(PLACEHOLDER, "%*", key)


def retyped(entry, old, new):
    """The entry of a key, for the same key with other types: "%@ files" as "%lld files"."""
    types = {n: t for n, t in placeholders(new)}

    def one(text):
        place = 0

        def spec(m):
            nonlocal place
            place += 1
            n = re.match(r"%(\d+)\$", m[0])
            return f"%{n[1]}${types[int(n[1])]}" if n else "%" + types[place]
        return "%%".join(re.sub(PLACEHOLDER, spec, part) for part in text.split("%%"))

    entry = json.loads(json.dumps(entry))
    for localization in entry.get("localizations", {}).values():
        for u in values(localization):
            u["value"] = one(u["value"])
    return entry


def english():
    """What stays English: {file pattern: texts, or None for the whole file}."""
    rules = []
    for n, line in enumerate(ENGLISH.read_text().splitlines(), 1):
        if line.strip() and not line.startswith("#"):
            f, _, text = line.partition(": ")
            rules.append((f.strip(), text.strip(), n))
    return rules


# MARK: The catalogs

def load(path):
    return json.loads(path.read_text()) if path.exists() else {"sourceLanguage": "en", "strings": {}, "version": "1.0"}


def save(path, catalog):
    """In the form that Xcode writes, so that opening it there changes nothing."""
    catalog["strings"] = dict(sorted(catalog["strings"].items(), key=lambda e: (e[0].lower(), e[0])))
    path.parent.mkdir(exist_ok=True)
    path.write_text(json.dumps(catalog, ensure_ascii=False, indent=2, separators=(",", " : ")) + "\n")


def unit(text):
    return {"stringUnit": {"state": "translated", "value": text}}


def values(localization):
    """All texts of one language of an entry: one, or one for each plural form."""
    if "stringUnit" in localization:
        yield localization["stringUnit"]
    for forms in localization.get("variations", {}).values():
        for form in forms.values():
            yield from values(form)


def placeholders(text):
    found = re.findall(r"%(?:(\d+)\$)?(@|l{0,2}[dufx]|\.\d+l?f)|(\$\{\w+\})", text.replace("%%", ""))
    return sorted((int(n) if n else i + 1, t) if t else (0, v) for i, (n, t, v) in enumerate(found))


def languages():
    return sorted({lang for path in (MAIN, PLIST, PHRASES) for e in load(path)["strings"].values() for lang in e.get("localizations", {})} - {"en"} | {"de"})


def plist_texts():
    """The keys of Info.plist that the system shows, with their English texts."""
    found = re.findall(r"^\s+(NS\w+UsageDescription): (.+)$", (APPLE / "project.yml").read_text(), re.M)
    return dict(found) | {"Acorn Bot": "Acorn Bot"}


def gather():
    """({catalog: {key: (where, English text if it is not the key)}}, forgotten literals, rules of texts-english.txt that nothing uses)"""
    sources, rules, used = Sources(), english(), set()
    wanted, forgotten = {MAIN: {}, PHRASES: {}}, []
    for name in sources.files:
        whole = [r for r in rules if r[1] == "*" and fnmatch.fnmatch(name, r[0])]
        used |= {r[2] for r in whole}
        if whole:
            continue
        here = [r for r in rules if fnmatch.fnmatch(name, r[0])]
        for x in sources.read(name):
            kind = sources.kind(x)
            if kind is None or not re.search(TEXT, x.words):
                continue
            key = x.key
            stays = [r for r in here if stays_english(r[1], key.strip(" ").replace("\n", "\\n"), kind)]
            used |= {r[2] for r in stays}
            if stays:
                continue
            if kind == "forgotten":
                if reads_like_text(x):
                    forgotten.append(x)
            else:
                wanted[PHRASES if kind == "phrase" else MAIN].setdefault(key, (f"{name}:{x.line}", x.english))
    wanted[PLIST] = {k: ("project.yml", t) for k, t in plist_texts().items()}
    return wanted, forgotten, [r for r in rules if r[2] not in used]


def check():
    wanted, forgotten, idle = gather()
    spoken = languages()
    problems = [f"{x.file}:{x.line}: not looked up, write String(localized: …): “{x.key[:90]}”" for x in forgotten]
    problems += [f"texts-english.txt:{n}: nothing uses “{t[:90]}”" for _, t, n in idle]
    for path, keys in wanted.items():
        entries = load(path)["strings"]
        known = {loose(k): k for k in entries}
        problems += [f"{where}: no entry in {path.name}: “{k[:90]}”" for k, (where, _) in keys.items() if loose(k) not in known]
        needed = {loose(k) for k in keys}
        problems += [f"{path.name}: nothing uses “{k[:90]}”" for form, k in known.items() if form not in needed]
        for k, entry in entries.items():
            if k in keys and entry.get("localizations", {}).get("en") != (unit(keys[k][1]) if keys[k][1] else None):
                problems.append(f"{path.name}: the English text of “{k[:90]}” is not the one in {keys[k][0]}")
            for lang in spoken:
                units = list(values(entry.get("localizations", {}).get(lang, {})))
                if not units or any(u["state"] != "translated" or not u["value"].strip() for u in units):
                    problems.append(f"{path.name}: no “{lang}” for “{k[:90]}”")
                for u in units if path != PLIST else []:
                    if placeholders(u["value"]) != placeholders(k):
                        problems.append(f"{path.name}: “{lang}” has other placeholders than “{k[:90]}”: “{u['value'][:90]}”")
    print("\n".join(problems) if problems else f"{sum(len(load(p)['strings']) for p in wanted)} texts, all in {', '.join(spoken)}.")
    return bool(problems)


def add():
    wanted, _, _ = gather()
    for path, keys in wanted.items():
        catalog = load(path)
        needed = {loose(k) for k in keys}
        known = {k for k in catalog["strings"]} | {loose(k) for k in catalog["strings"]}
        for k in keys:
            # "%lld min" and "%@ min" are two keys. `compiled` finds the one that is still missing.
            if loose(k) not in known:
                catalog["strings"][k] = {"extractionState": "manual"}
            if keys[k][1]:  # The key is not the English text, so that must be in the catalog too.
                for same in [e for c, e in catalog["strings"].items() if loose(c) == loose(k)]:
                    same.setdefault("localizations", {})["en"] = unit(keys[k][1])
        catalog["strings"] = {k: e for k, e in catalog["strings"].items() if loose(k) in needed}
        save(path, catalog)


def todo(lang):
    out = {}
    for path in (MAIN, PLIST, PHRASES):
        missing = {k: "" for k, e in load(path)["strings"].items() if not any(u["value"] for u in values(e.get("localizations", {}).get(lang, {})))}
        if missing:
            out[path.stem] = missing
    print(json.dumps(out, ensure_ascii=False, indent=1))


def fill(lang, file):
    """{"Localizable": {"%lld files": "%lld Dateien"}}; a plural is {"one": "…", "other": "…"}."""
    for name, texts in json.loads(Path(file).read_text()).items():
        path = CATALOGS / f"{name}.xcstrings"
        catalog = load(path)
        for k, v in texts.items():
            if k not in catalog["strings"]:
                sys.exit(f"{path.name} has no entry “{k}”")
            if not v:
                continue
            catalog["strings"][k].setdefault("localizations", {})[lang] = (
                unit(v) if isinstance(v, str) else {"variations": {"plural": {form: unit(t) for form, t in sorted(v.items())}}})
            catalog["strings"][k]["localizations"] = dict(sorted(catalog["strings"][k]["localizations"].items()))
        save(path, catalog)


def around(x):
    """The marks for one literal: spaces and dots at its ends join it to other texts and stay outside."""
    lead, tail = re.match(r"[ ·]*", x.src[x.start + 1:x.end - 1])[0], re.search(r"[ ·]*$", x.src[x.start + 1:x.end - 1])[0]
    if x.src[x.start:x.start + 3] == '"""':
        lead = tail = ""
    return [(x.start, x.start + 1 + len(lead) if lead else x.start, (f'"{lead}" + ' if lead else "") + "String(localized: " + ('"' if lead else "")),
            (x.end - 1 - len(tail) if tail else x.end, x.end, ('"' if tail else "") + ")" + (f' + "{tail}"' if tail else ""))]


def wrap(files):
    _, forgotten, _ = gather()
    sources = Sources()
    for file in files:
        name = str(Path(file).resolve().relative_to(APPLE)).replace("/Sources/", "/")
        src = sources.texts[name]
        marks = [m for x in forgotten if x.file == name for m in around(x)]
        for at, until, mark in sorted(marks, key=lambda m: m[:2], reverse=True):
            src = src[:at] + mark + src[until:]
        sources.files[name].write_text(src)


def compiled(folder):
    """The compiler knows the types: "%lld files" where this script guessed "%@ files", or both."""
    real, bad = {}, 0
    for f in Path(folder).rglob("*.stringsdata"):
        for table, entries in json.loads(f.read_text()).get("tables", {}).items():
            real.setdefault(table, set()).update(e["key"] for e in entries)
    stays = [t for _, t, _ in english()]
    for path in (MAIN, PHRASES):
        catalog, exact = load(path), real.get(path.stem, set())
        entries, forms = catalog["strings"], {loose(k) for k in exact}
        known = {}
        for k in entries:
            known.setdefault(loose(k), k)
        for k in sorted(exact - set(entries)):
            if old := known.get(loose(k)):
                entries[k] = retyped(entries[old], old, k)
                print(f"{path.name}: “{k}”, was “{old}”")
            elif re.search(TEXT, re.sub(PLACEHOLDER, "", k)) and not any(stays_english(t, k.strip(" "), "looked up") for t in stays):
                print(f"{path.name}: the compiler looks up “{k}”, which has no entry")
                bad += 1
        catalog["strings"] = {k: e for k, e in entries.items() if k in exact or loose(k) not in forms}
        save(path, catalog)
    return bool(bad)


if __name__ == "__main__":
    command, *rest = sys.argv[1:] or ["check"]
    commands = {"check": check, "add": add, "todo": todo, "fill": fill, "wrap": lambda *f: wrap(f), "compiled": compiled}
    if command not in commands:
        sys.exit(__doc__)
    sys.exit(commands[command](*rest))
