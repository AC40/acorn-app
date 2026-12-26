import SwiftUI

/// The order of the files. Folders always come first.
enum FileOrder: String, CaseIterable, Sendable {
    case name, date, size, kind

    var title: String {
        switch self {
        case .name: String(localized: "Name")
        case .date: String(localized: "Date changed")
        case .size: String(localized: "Size")
        case .kind: String(localized: "Kind")
        }
    }

    /// The direction one expects: A first, but the newest and largest first.
    var startsReversed: Bool { self == .date || self == .size }

    func directionTitle(reversed: Bool) -> String {
        switch self {
        case .name, .kind: reversed ? String(localized: "Z to A") : String(localized: "A to Z")
        case .date: reversed ? String(localized: "Newest first") : String(localized: "Oldest first")
        case .size: reversed ? String(localized: "Largest first") : String(localized: "Smallest first")
        }
    }
}

/// How the files are listed; kept on this device.
struct FileListing: Equatable, Sendable, RawRepresentable {
    static let key = "files.listing"
    var order = FileOrder.name
    var reversed = false
    /// Search also reads the text in the files.
    var searchesText = true

    init() {}
    init?(rawValue: String) {
        let p = rawValue.split(separator: "|").map(String.init)
        guard p.count == 3, let o = FileOrder(rawValue: p[0]) else { return nil }
        order = o
        reversed = p[1] == "1"
        searchesText = p[2] == "1"
    }
    var rawValue: String { "\(order.rawValue)|\(reversed ? 1 : 0)|\(searchesText ? 1 : 0)" }

    mutating func choose(_ o: FileOrder) {
        guard o != order else { return }
        order = o
        reversed = o.startsReversed
    }

    func sorted(_ entries: [FileEntry]) -> [FileEntry] {
        entries.sorted { a, b in
            if a.isDir != b.isDir { return a.isDir }
            let byName = a.name.localizedStandardCompare(b.name)
            let r: ComparisonResult
            switch order {
            case .name: r = byName
            case .date: r = (a.modifiedAt ?? .distantPast).compare(b.modifiedAt ?? .distantPast)
            // A folder has no size of its own.
            case .size: r = a.isDir ? .orderedSame : a.size == b.size ? .orderedSame : a.size < b.size ? .orderedAscending : .orderedDescending
            case .kind: r = a.fileExtension.localizedStandardCompare(b.fileExtension)
            }
            if r == .orderedSame { return byName == .orderedSame ? a.path < b.path : byName == .orderedAscending }
            return reversed ? r == .orderedDescending : r == .orderedAscending
        }
    }
}

/// Which files are shown.
enum FileKind: String, CaseIterable, Sendable {
    case documents, images, tables, code, media, archives

    var title: String {
        switch self {
        case .documents: String(localized: "Documents")
        case .images: String(localized: "Images")
        case .tables: String(localized: "Tables and data")
        case .code: String(localized: "Code")
        case .media: String(localized: "Audio and video")
        case .archives: String(localized: "Archives")
        }
    }

    var symbol: String {
        switch self {
        case .documents: "doc.text"
        case .images: "photo"
        case .tables: "tablecells"
        case .code: "chevron.left.forwardslash.chevron.right"
        case .media: "play.rectangle"
        case .archives: "archivebox"
        }
    }

    var extensions: Set<String> {
        switch self {
        case .documents: ["pdf", "md", "markdown", "txt", "rtf", "doc", "docx", "odt", "pages", "ppt", "pptx", "key", "epub", "eml", "log"]
        case .images: ["png", "jpg", "jpeg", "gif", "heic", "webp", "svg", "tiff", "tif", "bmp", "avif", "ico"]
        case .tables: ["csv", "tsv", "xls", "xlsx", "ods", "numbers", "json", "jsonl", "yaml", "yml", "toml", "xml", "sqlite", "db", "parquet", "ics", "vcf"]
        case .code: ["swift", "go", "py", "js", "mjs", "ts", "tsx", "jsx", "rs", "rb", "sh", "bash", "zsh", "c", "cc", "cpp", "h", "hpp", "java", "kt", "html", "css", "scss", "sql", "php", "lua", "ipynb"]
        case .media: ["mp3", "m4a", "wav", "aac", "flac", "ogg", "opus", "mp4", "mov", "m4v", "webm", "mkv", "avi"]
        case .archives: ["zip", "gz", "tar", "tgz", "bz2", "xz", "zst", "7z", "rar", "dmg"]
        }
    }

    /// By the ending of the name; only a name without a known one is judged by
    /// its type, which is often wrong (".ts" is a kind of video there).
    init?(name: String, mime: String) {
        let ending = name.fileExtension
        if let known = Self.allCases.first(where: { $0.extensions.contains(ending) }) { self = known }
        else if mime.hasPrefix("image/") { self = .images }
        else if mime.hasPrefix("audio/") || mime.hasPrefix("video/") { self = .media }
        else if mime.hasPrefix("text/plain") || mime == "application/pdf" { self = .documents }
        else { return nil }
    }

    /// Of audio and video: whether there is nothing to see.
    static func isSound(name: String, mime: String) -> Bool {
        mime.hasPrefix("audio/") || ["mp3", "m4a", "wav", "aac", "flac", "ogg", "opus"].contains(name.fileExtension)
    }

    func contains(_ e: FileEntry) -> Bool { !e.isDir && FileKind(name: e.name, mime: e.mimeType ?? "") == self }
}

extension String {
    /// The ending of a file's name: "pdf".
    var fileExtension: String { (self as NSString).pathExtension.lowercased() }
    /// Of a path in Files: "/reports" for "/reports/2026", "/" at the top.
    var folderAbove: String {
        let f = (self as NSString).deletingLastPathComponent
        return f.isEmpty ? "/" : f
    }
}

extension FileEntry {
    var fileExtension: String { name.fileExtension }
    /// The folder it is in: "/reports/2026".
    var folder: String { path.folderAbove }
}

/// The search field with the filter and the order next to it.
struct FileFindBar: View {
    @Binding var query: String
    @Binding var listing: FileListing
    @Binding var kind: FileKind?
    var focus: FocusState<Bool>.Binding

    var body: some View {
        HStack(spacing: 8) {
            SearchField(String(localized: "Search files"), text: $query)
                .focused(focus)
                #if os(macOS)
                .onKeyPress(.escape) {
                    guard !query.isEmpty else { return .ignored }
                    query = ""
                    return .handled
                }
                #endif
                .accessibilityIdentifier("files.search")
            Menu {
                FileKindItems(kind: $kind, listing: $listing)
            } label: {
                Image(systemName: kind == nil ? "line.3.horizontal.decrease" : "line.3.horizontal.decrease.circle.fill")
                    .foregroundStyle(kind == nil ? AcornColor.inkSecondary : AcornColor.accent)
            }
            .menuStyle(.button).buttonStyle(.acornIcon()).menuIndicator(.hidden).fixedSize()
            .help("Show only some files")
            .accessibilityLabel("Filter")
            .accessibilityValue(kind?.title ?? String(localized: "All files"))
            .accessibilityIdentifier("files.filter")
            Menu {
                FileOrderItems(listing: $listing)
            } label: { Image(systemName: "arrow.up.arrow.down") }
                .menuStyle(.button).buttonStyle(.acornIcon()).menuIndicator(.hidden).fixedSize()
                .help("Sort: \(listing.order.title), \(listing.order.directionTitle(reversed: listing.reversed).insideSentence)")
                .accessibilityLabel("Sort")
                .accessibilityValue("\(listing.order.title), \(listing.order.directionTitle(reversed: listing.reversed))")
                .accessibilityIdentifier("files.sort")
        }
        .padding(.horizontal, 14).padding(.bottom, 8)
    }
}

/// The menu that shows only some files.
struct FileKindItems: View {
    @Binding var kind: FileKind?
    @Binding var listing: FileListing

    var body: some View {
        Picker("Kind", selection: $kind) {
            Label("All files", systemImage: "doc.on.doc").tag(FileKind?.none)
            ForEach(FileKind.allCases, id: \.self) { k in Label(k.title, systemImage: k.symbol).tag(FileKind?.some(k)) }
        }
        .pickerStyle(.inline)
        Divider()
        Toggle("Search the text in files", isOn: $listing.searchesText)
    }
}

/// The menu for the order of the files.
struct FileOrderItems: View {
    @Binding var listing: FileListing

    var body: some View {
        Picker("Sort by", selection: Binding(get: { listing.order }, set: { listing.choose($0) })) {
            ForEach(FileOrder.allCases, id: \.self) { Text($0.title).tag($0) }
        }
        .pickerStyle(.inline)
        Picker("Direction", selection: $listing.reversed) {
            ForEach([listing.order.startsReversed, !listing.order.startsReversed], id: \.self) { r in
                Text(listing.order.directionTitle(reversed: r)).tag(r)
            }
        }
        .pickerStyle(.inline)
    }
}

/// A line of text that a search found, with the words marked.
struct FileSnippet: View {
    var hit: FileHit
    var query: String

    var body: some View {
        if let snippet = hit.snippet {
            (Text("Line \(hit.line ?? 1)  ").foregroundStyle(AcornColor.inkSecondary) + Text(Self.marked(snippet, query)))
                .font(.acornCaption).foregroundStyle(AcornColor.ink).lineLimit(2)
        }
    }

    static func marked(_ text: String, _ query: String) -> AttributedString {
        var a = AttributedString(text)
        for word in query.split(whereSeparator: \.isWhitespace) {
            var from = a.startIndex
            while from < a.endIndex, let r = a[from...].range(of: String(word), options: [.caseInsensitive, .diacriticInsensitive]) {
                a[r].backgroundColor = AcornColor.accentSoft
                a[r].inlinePresentationIntent = .stronglyEmphasized
                from = r.upperBound
            }
        }
        return a
    }
}
