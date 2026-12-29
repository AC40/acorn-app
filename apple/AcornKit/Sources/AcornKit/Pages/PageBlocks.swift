import Foundation

public enum PageBlock: Hashable, Sendable {
    case buttons([ButtonSpec])
    case invalid(String)

    public struct ButtonSpec: Hashable, Sendable {
        public var label: String
        public var kind: String
        public var target: String
    }

    public static let language = "acorn"

    public static func parse(_ code: String) -> PageBlock {
        var buttons: [ButtonSpec] = []
        for raw in code.components(separatedBy: .newlines) {
            guard let colon = raw.firstIndex(of: ":") else { continue }
            let key = raw[..<colon].trimmingCharacters(in: .whitespaces).lowercased()
            let value = raw[raw.index(after: colon)...].trimmingCharacters(in: .whitespaces)
            if key == "button" {
                buttons.append(ButtonSpec(label: value.split(whereSeparator: \.isWhitespace).joined(separator: " "), kind: "", target: ""))
            } else if key != "style", let i = buttons.indices.last, buttons[i].kind.isEmpty {
                buttons[i].kind = key
                buttons[i].target = value
            }
        }
        return buttons.isEmpty ? .invalid(String(localized: "Acorn cannot show this part of the page. Ask the bot to write it again.")) : .buttons(buttons)
    }
}
