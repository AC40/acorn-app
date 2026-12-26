import Foundation

/// The readable text of a mail and the names of its attachments.
struct MIMEMessage {
    private(set) var text = ""
    private(set) var attachments: [String] = []

    /// Apple's file: a line with the length, the mail, then a property list.
    init(emlx: Data) {
        guard let line = emlx.firstIndex(of: 10), let count = Int(String(decoding: emlx[emlx.startIndex..<line], as: UTF8.self).trimmingCharacters(in: .whitespaces)) else {
            self.init(emlx)
            return
        }
        self.init(emlx[(line + 1)..<min(line + 1 + max(count, 0), emlx.endIndex)])
    }

    init(_ data: Data) {
        let r = Self.read(data, depth: 0)
        text = r.text.replacing(#/\n{3,}/#, with: "\n\n").trimmingCharacters(in: .whitespacesAndNewlines)
        attachments = r.attachments
    }

    private static func read(_ data: Data, depth: Int, strip: Bool = true) -> (text: String, attachments: [String]) {
        let (headers, body) = split(data)
        let type = Header(headers["content-type"] ?? "text/plain")
        let disposition = Header(headers["content-disposition"] ?? "")
        if type.value.hasPrefix("multipart/"), let boundary = type["boundary"], depth < 12 {
            let parts = Self.parts(body, boundary: boundary)
            if type.value == "multipart/alternative" {
                // The same text in several forms, best last. Plain text is the
                // easiest to read, unless the sender left it empty.
                let read = parts.map { (Header(split($0).headers["content-type"] ?? "text/plain").value, Self.read($0, depth: depth + 1, strip: parts.count == 1)) }
                // Some senders put HTML tags into it: then the HTML form is better.
                let best = read.first { $0.0 == "text/plain" && $0.1.text.contains { !$0.isWhitespace } && !HTMLText.hasTags($0.1.text) } ?? read.last { $0.1.text.contains { !$0.isWhitespace } }
                return (best?.1.text ?? "", read.flatMap(\.1.attachments))
            }
            let read = parts.map { Self.read($0, depth: depth + 1) }
            return (read.map(\.text).filter { !$0.isEmpty }.joined(separator: "\n\n"), read.flatMap(\.attachments))
        }
        let name = (disposition["filename"] ?? type["name"]).map(decodeWords)
        if disposition.value == "attachment" || (name != nil && !type.value.hasPrefix("text/")) || !(type.value.hasPrefix("text/") || type.value.isEmpty) {
            if type.value == "message/rfc822", depth < 12, disposition.value != "attachment" { return read(decode(body, headers), depth: depth + 1) }
            return ("", [name ?? type.value])
        }
        let string = Self.string(decode(body, headers), charset: type["charset"]).replacingOccurrences(of: "\r\n", with: "\n")
        if type.value == "text/html" { return (HTMLText.plain(string), []) }
        return (strip && HTMLText.hasTags(string) ? HTMLText.plain(string.replacingOccurrences(of: "\n", with: "<br>")) : string, [])
    }

    // MARK: Parts

    private static func split(_ data: Data) -> (headers: [String: String], body: Data) {
        let crlf = data.range(of: Data("\r\n\r\n".utf8)), lf = data.range(of: Data("\n\n".utf8))
        let end = [crlf, lf].compactMap { $0 }.min { $0.lowerBound < $1.lowerBound }
        let head = string(data[data.startIndex..<(end?.lowerBound ?? data.endIndex)], charset: nil)
        var headers: [String: String] = [:], last = ""
        for line in head.split(whereSeparator: \.isNewline) {
            if line.first == " " || line.first == "\t" { headers[last]? += " " + line.trimmingCharacters(in: .whitespaces); continue }
            guard let colon = line.firstIndex(of: ":") else { continue }
            last = line[..<colon].lowercased()
            if headers[last] == nil { headers[last] = line[line.index(after: colon)...].trimmingCharacters(in: .whitespaces) } else { last = "" }
        }
        return (headers, end.map { data[$0.upperBound...] } ?? Data())
    }

    private static func parts(_ body: Data, boundary: String) -> [Data] {
        let mark = Data("--\(boundary)".utf8)
        var out: [Data] = [], start: Data.Index?, at = body.startIndex
        while let r = body.range(of: mark, in: at..<body.endIndex) {
            at = r.upperBound
            // A boundary stands at the start of a line.
            guard r.lowerBound == body.startIndex || body[r.lowerBound - 1] == 10 else { continue }
            if let s = start, s <= r.lowerBound { out.append(body[s..<r.lowerBound]) }
            let line = body[r.upperBound...].firstIndex(of: 10) ?? body.endIndex
            if body[r.upperBound...].starts(with: Data("--".utf8)) { return out }
            start = min(line + 1, body.endIndex)
            at = start ?? body.endIndex
        }
        if let s = start, s < body.endIndex { out.append(body[s...]) } // cut off
        return out
    }

    private static func decode(_ body: Data, _ headers: [String: String]) -> Data {
        switch (headers["content-transfer-encoding"] ?? "").lowercased().trimmingCharacters(in: .whitespaces) {
        case "base64": Data(base64Encoded: Data(body.filter { $0 != 13 && $0 != 10 && $0 != 32 }), options: .ignoreUnknownCharacters) ?? Data()
        case "quoted-printable": quotedPrintable(body, header: false)
        default: body
        }
    }

    private static func quotedPrintable(_ data: Data, header: Bool) -> Data {
        let b = [UInt8](data)
        var out = Data(capacity: b.count), i = 0
        func hex(_ c: UInt8) -> UInt8? {
            switch c {
            case 48...57: c - 48
            case 65...70: c - 55
            case 97...102: c - 87
            default: nil
            }
        }
        while i < b.count {
            if b[i] == 61 { // =
                if i + 2 < b.count, let h = hex(b[i + 1]), let l = hex(b[i + 2]) { out.append(h << 4 | l); i += 3; continue }
                if i + 1 < b.count, b[i + 1] == 10 { i += 2; continue }
                if i + 2 < b.count, b[i + 1] == 13, b[i + 2] == 10 { i += 3; continue }
            }
            out.append(header && b[i] == 95 ? 32 : b[i])
            i += 1
        }
        return out
    }

    static func string(_ data: Data, charset: String?) -> String {
        if let charset, charset.lowercased() != "utf-8" {
            let cf = CFStringConvertIANACharSetNameToEncoding(charset as CFString)
            if cf != kCFStringEncodingInvalidId {
                // Mails that say ISO-8859-1 often hold Windows characters.
                let e = cf == CFStringEncoding(CFStringBuiltInEncodings.isoLatin1.rawValue) ? .windowsCP1252 : String.Encoding(rawValue: CFStringConvertEncodingToNSStringEncoding(cf))
                if let s = String(data: data, encoding: e) { return s }
            }
        }
        return String(data: data, encoding: .utf8) ?? String(data: data, encoding: .windowsCP1252) ?? String(decoding: data, as: UTF8.self)
    }

    /// "=?utf-8?B?…?=" in a header.
    static func decodeWords(_ s: String) -> String {
        s.replacing(#/\?=\s+=\?/#, with: "?==?").replacing(#/=\?([^?\s]+)\?([bBqQ])\?([^?]*)\?=/#) { m in
            let raw = Data(m.3.utf8)
            let data = m.2.lowercased() == "b" ? Data(base64Encoded: raw, options: .ignoreUnknownCharacters) ?? Data() : quotedPrintable(raw, header: true)
            return string(data, charset: String(m.1))
        }
    }

    /// `text/plain; charset="utf-8"; name*=utf-8''a%20b.txt`
    private struct Header {
        var value: String
        private var values: [String: String] = [:]

        init(_ s: String) {
            var fields: [String] = [], field = "", quoted = false
            for c in s {
                if c == "\"" { quoted.toggle() } else if c == ";", !quoted { fields.append(field); field = "" } else { field.append(c) }
            }
            fields.append(field)
            value = fields[0].trimmingCharacters(in: .whitespaces).lowercased()
            var pieces: [String: [(Int, String)]] = [:]
            for f in fields.dropFirst() {
                guard let eq = f.firstIndex(of: "=") else { continue }
                var key = f[..<eq].trimmingCharacters(in: .whitespaces).lowercased(), v = f[f.index(after: eq)...].trimmingCharacters(in: .whitespaces)
                if key.hasSuffix("*") {
                    key.removeLast()
                    if let r = v.range(of: "''") { v = String(v[r.upperBound...]) }
                    v = v.removingPercentEncoding ?? v
                }
                // A long name in pieces: filename*0=…; filename*1=…
                if let star = key.lastIndex(of: "*"), let n = Int(key[key.index(after: star)...]) { pieces[String(key[..<star]), default: []].append((n, v)) } else { values[key] = v }
            }
            for (k, list) in pieces { values[k] = list.sorted { $0.0 < $1.0 }.map(\.1).joined() }
        }

        subscript(key: String) -> String? { values[key].flatMap { $0.isEmpty ? nil : $0 } }
    }
}

/// HTML to plain text: paragraphs, lists and links, nothing else. It loads
/// nothing and runs nothing.
enum HTMLText {
    private static let breaks: Set<String> = ["p", "div", "br", "tr", "table", "h1", "h2", "h3", "h4", "h5", "h6", "ul", "ol", "blockquote", "hr", "section", "article", "header", "footer", "pre"]
    private static let hidden: Set<String> = ["style", "script", "head", "title", "noscript"]
    private static let entities = ["amp": "&", "lt": "<", "gt": ">", "quot": "\"", "apos": "'", "nbsp": " ", "ndash": "–", "mdash": "—", "hellip": "…", "euro": "€", "copy": "©", "reg": "®",
                                   "auml": "ä", "ouml": "ö", "uuml": "ü", "Auml": "Ä", "Ouml": "Ö", "Uuml": "Ü", "szlig": "ß", "eacute": "é", "egrave": "è", "agrave": "à", "ccedil": "ç",
                                   "rsquo": "’", "lsquo": "‘", "ldquo": "“", "rdquo": "”", "bdquo": "„", "bull": "•", "middot": "·", "zwnj": "", "shy": "", "laquo": "«", "raquo": "»"]

    static func hasTags(_ text: String) -> Bool { text.contains(#/(?i)<\/(p|div|a|b|i|u|em|strong|span|td|tr|table|li|ul|ol|font|h[1-6]|body|html|center|sup|sub|small)>/#) }

    static func plain(_ html: String) -> String {
        var out = "", space = false, link: (url: String, from: Int)?, length = 0
        let s = Array(html.unicodeScalars)
        var i = 0
        func add(_ t: String) { out += t; length += t.unicodeScalars.count }
        func newline() { if !out.isEmpty { add("\n") }; space = false }
        func find(_ text: String, from: Int) -> Int? {
            let t = Array(text.unicodeScalars)
            guard s.count >= t.count, from <= s.count - t.count else { return nil }
            return (from...(s.count - t.count)).first { p in t.indices.allSatisfy { s[p + $0].properties.lowercaseMapping == t[$0].properties.lowercaseMapping } }
        }
        /// Any other "<" is text that the sender did not escape.
        func startsTag(_ next: Unicode.Scalar) -> Bool { next.isASCII && next.properties.isAlphabetic || "/!?".unicodeScalars.contains(next) }
        while i < s.count {
            let c = s[i]
            if c == "<", i + 1 < s.count, startsTag(s[i + 1]) {
                if i + 3 < s.count, s[i + 1] == "!", s[i + 2] == "-", s[i + 3] == "-" { i = find("-->", from: i).map { $0 + 3 } ?? s.count; continue }
                guard let end = s[i...].firstIndex(of: ">") else { break }
                let tag = String(String.UnicodeScalarView(s[(i + 1)..<end]))
                let closing = tag.hasPrefix("/")
                let name = tag.drop { $0 == "/" }.prefix { $0.isLetter || $0.isNumber }.lowercased()
                i = end + 1
                if hidden.contains(name), !closing { i = find("</\(name)", from: i) ?? s.count; continue }
                if breaks.contains(name) { newline() }
                if name == "li", !closing { newline(); add("- ") }
                if name == "td" || name == "th", closing { space = true }
                if name == "a" {
                    if closing, let l = link {
                        // Show where a link goes, unless its text says so already.
                        let shown = String(out.unicodeScalars.suffix(max(length - l.from, 0))).trimmingCharacters(in: .whitespacesAndNewlines)
                        if !shown.isEmpty, l.url.count < 200, !l.url.contains(shown), !shown.contains(l.url) { add(" (\(l.url))") }
                        link = nil
                    } else if !closing, let m = tag.firstMatch(of: #/(?i)href\s*=\s*["']?(https?:[^"'\s>]+)/#) {
                        link = (String(m.1).replacingOccurrences(of: "&amp;", with: "&"), length)
                    }
                }
                continue
            }
            var text = String(c)
            if c == "&", let end = s[i..<min(i + 12, s.count)].firstIndex(of: ";") {
                let name = String(String.UnicodeScalarView(s[(i + 1)..<end]))
                var known = entities[name]
                if name.hasPrefix("#") {
                    let code = name.dropFirst().lowercased().hasPrefix("x") ? UInt32(name.dropFirst(2), radix: 16) : UInt32(name.dropFirst())
                    known = code.flatMap(Unicode.Scalar.init).map { String($0) }
                }
                if let known { text = known; i = end }
            }
            i += 1
            if text.unicodeScalars.allSatisfy({ $0.properties.isWhitespace }), !text.isEmpty { space = true; continue }
            // Newsletters fill their preview with characters nobody sees.
            if text.unicodeScalars.allSatisfy({ $0.properties.isDefaultIgnorableCodePoint || $0 == "\u{034F}" }) { continue }
            if space, let last = out.unicodeScalars.last, last != "\n" { add(" ") }
            space = false
            add(text)
        }
        return out.split(separator: "\n", omittingEmptySubsequences: false).map { $0.trimmingCharacters(in: .whitespaces) }.joined(separator: "\n")
            .replacing(#/\n{3,}/#, with: "\n\n").trimmingCharacters(in: .whitespacesAndNewlines)
    }
}
