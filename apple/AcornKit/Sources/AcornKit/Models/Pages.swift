import Foundation

public struct FileSource: Codable, Hashable, Sendable {
    @Lenient public var root: String
    @Lenient public var path: String

    public init(root: String, path: String) {
        self.root = root
        self.path = path
    }

    public var fileRoot: FileRoot? {
        if root == "shared" { return .shared }
        if root.hasPrefix("bot:") { return .bot(String(root.dropFirst(4))) }
        return nil
    }

    public var folder: String {
        let parent = (path as NSString).deletingLastPathComponent
        return parent.isEmpty ? "/" : parent
    }
}

public struct SentFile: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    @Lenient public var mimeType: String
    @Lenient public var size: Int
    @Lenient public var url: String
    public var source: FileSource?

    public init(id: String, name: String, mimeType: String, size: Int, url: String, source: FileSource? = nil) {
        self.id = id
        self.name = name
        self.mimeType = mimeType
        self.size = size
        self.url = url
        self.source = source
    }

    public var attachment: AttachmentRef { AttachmentRef(id: id, name: name, mimeType: mimeType, size: size, url: url) }

    public var isImage: Bool {
        let ext = (name as NSString).pathExtension.lowercased()
        return mimeType.hasPrefix("image/") && !["svg", "tif", "tiff", "psd"].contains(ext) && mimeType != "image/svg+xml"
    }
}

public struct FilesData: Codable, Hashable, Sendable {
    @Lenient public var files: [SentFile]
    public init(files: [SentFile]) { self.files = files }
}

public enum PageFormat: String, OpenEnum {
    case markdown, html
    public static var unknownValue: Self { .markdown }

    public var label: String { self == .html ? "HTML" : "Markdown" }
    public var fileExtension: String { self == .html ? "html" : "md" }
}

public struct Page: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var botId: String
    @Lenient public var name: String
    @Lenient public var title: String
    @Lenient public var format: PageFormat
    @Lenient public var version: Int
    @Lenient public var excerpt: String
    @Lenient public var size: Int
    public var createdAt: Date
    public var updatedAt: Date
    @Lenient public var updatedBy: String
    public var content: String?

    public init(id: String, botId: String, name: String, title: String, format: PageFormat = .markdown, version: Int = 1,
                excerpt: String = "", size: Int = 0, createdAt: Date, updatedAt: Date? = nil, updatedBy: String = "bot", content: String? = nil) {
        self.id = id
        self.botId = botId
        self.name = name
        self.title = title
        self.format = format
        self.version = version
        self.excerpt = excerpt
        self.size = size
        self.createdAt = createdAt
        self.updatedAt = updatedAt ?? createdAt
        self.updatedBy = updatedBy
        self.content = content
    }

    public var summary: Page {
        var p = self
        p.content = nil
        return p
    }
}

public struct PageVersion: Codable, Hashable, Identifiable, Sendable {
    public var pageId: String
    public var version: Int
    @Lenient public var title: String
    @Lenient public var format: PageFormat
    @Lenient public var size: Int
    @Lenient public var source: String
    public var restoredFrom: Int?
    public var createdAt: Date
    public var content: String?
    public var id: Int { version }

    public init(pageId: String, version: Int, title: String, format: PageFormat = .markdown, size: Int = 0, source: String = "write",
                restoredFrom: Int? = nil, createdAt: Date, content: String? = nil) {
        self.pageId = pageId
        self.version = version
        self.title = title
        self.format = format
        self.size = size
        self.source = source
        self.restoredFrom = restoredFrom
        self.createdAt = createdAt
        self.content = content
    }
}

public struct PageCardData: Codable, Hashable, Sendable {
    public var pageId: String
    @Lenient public var name: String
    @Lenient public var title: String
    @Lenient public var format: PageFormat
    @Lenient public var version: Int
    @Lenient public var action: String
    @Lenient public var excerpt: String

    public init(pageId: String, name: String, title: String, format: PageFormat = .markdown, version: Int = 1, action: String = "created", excerpt: String = "") {
        self.pageId = pageId
        self.name = name
        self.title = title
        self.format = format
        self.version = version
        self.action = action
        self.excerpt = excerpt
    }
}

public struct PageDeletedEvent: Codable, Hashable, Sendable {
    public var id: String
    public var botId: String?
}

public enum PageSandbox {
    public static let csp = "default-src 'none'; script-src 'unsafe-inline' 'unsafe-eval'; style-src 'unsafe-inline'; "
        + "img-src data: blob:; font-src data:; media-src data: blob:; connect-src 'none'; frame-src 'none'; "
        + "child-src 'none'; worker-src 'none'; object-src 'none'; form-action 'none'; base-uri 'none'"

    /// A WebKit content rule list that blocks every load from the network or
    /// the disk (a second wall behind the policy).
    /// One rule for each scheme: WebKit's filters know no "a or b", and a
    /// list with one bad rule is refused as a whole.
    public static let blockRules = "[" + ["^https?:", "^wss?:", "^ftp:", "^file:"]
        .map { #"{"trigger":{"url-filter":"\#($0)"},"action":{"type":"block"}}"# }.joined(separator: ",") + "]"

    static let meta = #"<meta http-equiv="Content-Security-Policy" content="\#(csp)">"#
        + #"<meta name="viewport" content="width=device-width, initial-scale=1">"#

    public static func wrap(_ html: String) -> String { insertInHead(html, meta) }

    public static let narrowStyle = "<style>body{overflow-wrap:break-word}img,video,canvas,svg[viewBox]{max-width:100%}"
        + "img,video,canvas{height:auto}pre{white-space:pre-wrap}</style>"

    public static let narrowTables = """
    for (const t of document.querySelectorAll('table')) {
      const wide = () => t.getBoundingClientRect().right > Math.min(document.documentElement.clientWidth, screen.width) + 1;
      if (!wide()) continue;
      const all = [t, ...t.querySelectorAll('td,th')], before = all.map(e => e.style.cssText);
      for (const e of all) {
        if (e === t) { e.style.width = '100%'; continue; }
        e.style.overflowWrap = 'anywhere'; e.style.minWidth = '5em';
      }
      if (wide()) all.forEach((e, i) => { e.style.cssText = before[i]; });
    }
    """

    public static func withHead(_ html: String, _ markup: String) -> String { insertInHead(html, markup) }

    static func insertInHead(_ html: String, _ meta: String) -> String {
        var from = html.startIndex
        while let r = html.range(of: "<head", options: .caseInsensitive, range: from..<html.endIndex) {
            if r.upperBound < html.endIndex, html[r.upperBound] == ">" || html[r.upperBound].isWhitespace,
               let close = html[r.upperBound...].firstIndex(of: ">") {
                let i = html.index(after: close)
                return String(html[..<i]) + meta + String(html[i...])
            }
            from = r.upperBound
        }
        var i = html.startIndex
        for tag in ["<!doctype", "<html"] {
            let start = html[i...].firstIndex(where: { !$0.isWhitespace }) ?? html.endIndex
            if html[start...].range(of: tag, options: [.caseInsensitive, .anchored]) != nil,
               let close = html[start...].firstIndex(of: ">") {
                i = html.index(after: close)
            }
        }
        return String(html[..<i]) + "<head>" + meta + "</head>" + String(html[i...])
    }

    public enum Decision: Equatable, Sendable {
        case allow
        case openOutside(URL)
        case send(String)
        case block
    }

    public static func decide(_ url: URL?) -> Decision {
        guard let url, let scheme = url.scheme?.lowercased() else { return .block }
        switch scheme {
        case "about":
            return ["about:blank", "about:srcdoc"].contains(url.absoluteString.lowercased().components(separatedBy: "#")[0]) ? .allow : .block
        case "http", "https", "mailto":
            return .openOutside(url)
        case "acorn":
            return actionText(url).map(Decision.send) ?? .block
        default:
            return .block
        }
    }

    public static func actionText(_ url: URL) -> String? {
        guard url.scheme?.lowercased() == "acorn", url.host?.lowercased() == "action",
              let text = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems?.first(where: { $0.name == "text" })?.value
        else { return nil }
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        return t.isEmpty ? nil : String(t.prefix(2000))
    }
}
