import Foundation

struct GlassInLabels {
    let found: [String]

    init(files: [(name: String, text: String)]) {
        let sources = files.map { Source(name: $0.name, text: $0.text as NSString) }
        let parts = sources.map { $0.blocks(after: Self.declaration).filter { $0.name != "body" } }
        var views: Set<String> = []
        var members = Array(repeating: Set<String>(), count: sources.count)
        var grew = true
        while grew {
            grew = false
            for (n, declared) in parts.enumerated() {
                for part in declared {
                    let isView = part.kind == "struct"
                    guard !(isView ? views : members[n]).contains(part.name) else { continue }
                    guard Self.drawsGlass(part.body) || (!isView && Self.uses(part.body, views: views, members: members[n])) else { continue }
                    if isView { views.insert(part.name) } else { members[n].insert(part.name) }
                    grew = true
                }
            }
        }
        found = sources.enumerated().flatMap { n, source in
            source.blocks(after: Self.label)
                .filter { Self.drawsGlass($0.body) || Self.uses($0.body, views: views, members: members[n]) }
                .map { "\(source.name):\($0.line)" }
        }
    }

    private static let declaration = try! NSRegularExpression(pattern: #"\b(struct|var|func) (\w+)[^\n{=]*\{"#)
    private static let label = try! NSRegularExpression(pattern: #"label: \{|\bButton\(action: [^{}\n]*\) \{"#)
    private static let word = try! NSRegularExpression(pattern: #"(?<![\w.])(\w+)(<[^>\n]*>)?(\s*[({])?"#)

    private static func drawsGlass(_ body: String) -> Bool {
        body.replacingOccurrences(of: ".buttonStyle(.acornFloating(", with: "").contains(".acornFloating(") || body.contains(".glassEffect(")
    }

    private static func uses(_ body: String, views: Set<String>, members: Set<String>) -> Bool {
        let code = body.replacingOccurrences(of: #""[^"\n]*""#, with: "\"\"", options: .regularExpression)
        let text = code as NSString
        return word.matches(in: code, range: NSRange(location: 0, length: text.length)).contains { match in
            let name = text.substring(with: match.range(at: 1))
            let end = match.range(at: 1).upperBound
            let namesAnArgument = end < text.length && text.character(at: end) == UInt16(UInt8(ascii: ":"))
            return views.contains(name) && match.range(at: 3).location != NSNotFound || members.contains(name) && !namesAnArgument
        }
    }

    private struct Block { var kind: String, name: String, line: Int, body: String }

    private struct Source {
        var name: String
        var text: NSString

        func blocks(after opening: NSRegularExpression) -> [Block] {
            let units = Array((text as String).utf16)
            return opening.matches(in: text as String, range: NSRange(location: 0, length: text.length)).map { match in
                var depth = 1
                var end = match.range.upperBound
                while end < units.count, depth > 0 {
                    depth += units[end] == 123 ? 1 : units[end] == 125 ? -1 : 0
                    end += 1
                }
                let named = match.numberOfRanges > 2
                return Block(kind: named ? text.substring(with: match.range(at: 1)) : "", name: named ? text.substring(with: match.range(at: 2)) : "",
                             line: units[..<match.range.location].count { $0 == 10 } + 1,
                             body: text.substring(with: NSRange(location: match.range.upperBound, length: end - match.range.upperBound)))
            }
        }
    }
}
