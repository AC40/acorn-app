import SwiftUI
import QuickLook
#if os(macOS)
import AppKit
#endif

/// A text file to show with line numbers.
struct FileReading: Identifiable, Hashable {
    var root: FileRoot
    var path: String
    var name: String
    /// Lines to go to and mark (a quote that was opened).
    var lines: ClosedRange<Int>?
    var id: String { "\(root.queryValue)|\(path)" }

    init(root: FileRoot, path: String, name: String? = nil, lines: ClosedRange<Int>? = nil) {
        self.root = root
        self.path = path
        self.name = name.flatMap { $0.isEmpty ? nil : $0 } ?? (path as NSString).lastPathComponent
        self.lines = lines
    }
}

/// Reads a text file. Lines picked here go into a message as a quote with
/// the file's name and the line numbers.
struct TextFileView: View {
    var file: FileReading
    /// The bot or group whose message gets the quote; nil asks.
    var target: String?
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app: AppModel?
    @Environment(\.dismiss) private var dismiss
    @State private var lines: [String]?
    @State private var error: AcornError?
    @State private var selection = LineSelection()
    @State private var preview: URL?
    #if os(macOS)
    /// Where the drawn lines are, for a drag over them. Not state: a change
    /// must not draw anything.
    @State private var frames = LineFrames()

    private static let space = "file-lines"
    #endif

    var body: some View {
        #if os(macOS)
        VStack(spacing: 0) {
            HStack(spacing: 10) {
                VStack(alignment: .leading, spacing: 1) {
                    Text(file.name).font(.acornTitle).foregroundStyle(AcornColor.ink).lineLimit(1).truncationMode(.middle)
                    Text(place).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).lineLimit(1).truncationMode(.middle)
                }
                Spacer(minLength: 8)
                Button { quickLook() } label: { Image(systemName: "eye") }
                    .buttonStyle(.acornIcon()).help("Quick Look").accessibilityLabel("Quick Look")
            }
            .padding(.horizontal, 20).padding(.top, 16).padding(.bottom, 12)
            Divider()
            content
            Divider()
            HStack(spacing: 10) {
                Text(status).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).lineLimit(1)
                Spacer(minLength: 8)
                Button("Done") { dismiss() }.buttonStyle(.acornSecondary(small: true)).keyboardShortcut(.cancelAction)
                quoteButton
            }
            .padding(.horizontal, 20).padding(.vertical, 12)
        }
        .background(AcornColor.canvas)
        .macSheetFrame(width: 780, height: 640, minWidth: 560, minHeight: 380)
        .filePreview($preview)
        .task { await load() }
        #else
        NavigationStack {
            content
                .background(AcornColor.canvas)
                .navigationTitle(file.name)
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) { Button("Done") { dismiss() } }
                    ToolbarItem(placement: .primaryAction) {
                        Button { quickLook() } label: { Label("Quick Look", systemImage: "eye") }
                    }
                }
                .safeAreaInset(edge: .bottom) {
                    // Side by side where the words fit on one line, else the button below.
                    let words = Text(status).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                    ViewThatFits(in: .horizontal) {
                        HStack(spacing: 10) {
                            words.lineLimit(1)
                            Spacer(minLength: 8)
                            quoteButton
                        }
                        VStack(alignment: .leading, spacing: 8) {
                            words.fixedSize(horizontal: false, vertical: true)
                            quoteButton.frame(maxWidth: .infinity, alignment: .trailing)
                        }
                    }
                    .padding(.horizontal, 14).padding(.vertical, 10)
                    .acornFloating(radius: Radius.xl)
                    .padding(.horizontal, 12).padding(.bottom, 6)
                }
        }
        .filePreview($preview)
        .task { await load() }
        #endif
    }

    private var place: String {
        let owner: String
        switch file.root {
        case .shared: owner = String(localized: "Shared")
        case .bot(let id): owner = String(localized: "\(store.bot(id)?.name ?? String(localized: "Bot"))'s files")
        }
        let folder = (String(file.path.drop { $0 == "/" }) as NSString).deletingLastPathComponent
        return folder.isEmpty ? owner : "\(owner) · \(folder)"
    }

    private var status: String {
        guard let lines else { return " " }
        guard let r = selection.range else {
            #if os(macOS)
            return String(localized: "Click a line or drag over several to quote them.")
            #else
            return String(localized: "Tap the first line, then the last.")
            #endif
        }
        let long = selection.text(in: lines).count > ReplyRef.maxQuote
        let picked = r.count == 1 ? String(localized: "Line \(r.lowerBound)") : String(localized: "Lines \(r.lowerBound)–\(r.upperBound)")
        return long ? String(localized: "\(picked). Only the first \(ReplyRef.maxQuote.formatted()) characters are quoted.") : picked
    }

    // MARK: Lines

    @ViewBuilder private var content: some View {
        if let lines {
            if let error { ErrorMessageView(error).padding(12) }
            if lines.allSatisfy(\.isEmpty) {
                EmptyStateView(symbol: "doc", title: String(localized: "Empty file"), message: String(localized: "There is no text in \(file.name)."))
            } else {
                ScrollViewReader { proxy in
                    ScrollView {
                        LazyVStack(alignment: .leading, spacing: 0) {
                            ForEach(lines.indices, id: \.self) { i in row(i + 1, lines[i], digits: "\(lines.count)".count) }
                        }
                        .padding(.vertical, 8)
                        #if os(macOS)
                        .coordinateSpace(.named(Self.space))
                        .contentShape(Rectangle())
                        .gesture(picking)
                        #endif
                    }
                    .onAppear {
                        guard let first = file.lines?.lowerBound, lines.indices.contains(first - 1) else { return }
                        Task { proxy.scrollTo(first, anchor: .center) }
                    }
                }
                .accessibilityIdentifier("file.lines")
            }
        } else if let error {
            ErrorMessageView(error) { self.error = nil; Task { await load() } }
                .padding(20).frame(maxHeight: .infinity, alignment: .top)
        } else {
            SkeletonRows(count: 8, avatar: false).frame(maxHeight: .infinity, alignment: .top)
        }
    }

    private func row(_ n: Int, _ text: String, digits: Int) -> some View {
        let on = selection.contains(n)
        return HStack(alignment: .firstTextBaseline, spacing: 12) {
            Text("\(n)").monospacedDigit()
                .foregroundStyle(on ? AcornColor.accent : AcornColor.inkTertiary)
                .frame(width: CGFloat(digits) * 7.5 + 6, alignment: .trailing)
            Text(text.isEmpty ? " " : text).foregroundStyle(AcornColor.ink)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .font(.system(size: 12, design: .monospaced))
        #if os(macOS)
        .padding(.vertical, 1.5)
        #else
        .padding(.vertical, 4)
        #endif
        .padding(.horizontal, 12)
        .background(on ? AcornColor.accentSoft : .clear)
        .contentShape(Rectangle())
        #if os(macOS)
        .onGeometryChange(for: CGRect.self) { $0.frame(in: .named(Self.space)) } action: { [frames] in frames.rows[n] = $0 }
        .onDisappear { [frames] in frames.rows[n] = nil }
        #else
        .onTapGesture {
            Haptics.selection()
            selection.tap(n)
        }
        #endif
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Line \(n): \(text)")
        .accessibilityAddTraits(on ? [.isButton, .isSelected] : .isButton)
        .accessibilityAction { selection.tap(n) }
    }

    #if os(macOS)
    private var picking: some Gesture {
        DragGesture(minimumDistance: 0, coordinateSpace: .named(Self.space))
            .onChanged { v in
                guard let line = frames.line(at: v.location.y) else { return }
                if v.translation == .zero, !NSEvent.modifierFlags.contains(.shift) {
                    selection.start(line)
                } else if selection.head != line {
                    selection.extend(to: line)
                }
            }
    }
    #endif

    // MARK: Quote

    @ViewBuilder private var quoteButton: some View {
        if app != nil {
            if let target = target ?? owner {
                Button { quote(to: target) } label: { Text("Quote in Message") }
                    .buttonStyle(.acornPrimary(small: true))
                    #if os(macOS)
                    .keyboardShortcut(.defaultAction)
                    #endif
                    .disabled(selection.range == nil)
                    .help("Puts these lines into your message to \(name(target))")
                    .accessibilityIdentifier("file.quote")
            } else {
                // A shared file belongs to no bot in particular.
                Menu {
                    ForEach(store.chats) { chat in Button(name(chat.id)) { quote(to: chat.id) } }
                } label: { Text("Quote in Message to…") }
                    .menuStyle(.button).buttonStyle(.acornPrimary(small: true)).menuIndicator(.hidden).fixedSize()
                    .disabled(selection.range == nil || store.chats.isEmpty)
                    .accessibilityIdentifier("file.quote")
            }
        }
    }

    /// The bot whose folder the file is in.
    private var owner: String? {
        if case .bot(let id) = file.root, store.bot(id) != nil { return id }
        return nil
    }

    private func name(_ id: String) -> String { store.bot(id)?.name ?? store.group(id)?.name ?? String(localized: "the bot") }

    private func quote(to id: String) {
        guard let app, let lines, let r = selection.range else { return }
        app.quote(MessageQuote(file: QuotedFile(root: file.root.queryValue, path: file.path, fromLine: r.lowerBound, toLine: r.upperBound),
                               text: selection.text(in: lines)), in: id)
        dismiss()
    }

    private func load() async {
        do {
            let data = try await store.api.fileContent(root: file.root, path: file.path)
            guard let found = TextFiles.lines(data) else {
                throw AcornError(code: "not_text", message: String(localized: "\(file.name) is not a text file."), hint: String(localized: "Open it with Quick Look instead."))
            }
            if let r = file.lines, r.lowerBound <= found.count { selection = LineSelection(r.lowerBound...min(r.upperBound, found.count)) }
            lines = found
        } catch { self.error = AcornError.from(error) }
    }

    private func quickLook() {
        Task {
            do {
                preview = try FileExport.temporaryFile(try await store.api.fileContent(root: file.root, path: file.path), name: file.name)
                error = nil
            }
            catch { self.error = AcornError.from(error) }
        }
    }
}

#if os(macOS)
/// The places of the lines on screen.
final class LineFrames {
    var rows: [Int: CGRect] = [:]

    /// The line at a height; above and below the text, the nearest one.
    func line(at y: CGFloat) -> Int? {
        if let hit = rows.first(where: { $0.value.minY <= y && y < $0.value.maxY }) { return hit.key }
        return rows.min { abs($0.value.midY - y) < abs($1.value.midY - y) }?.key
    }
}
#endif

extension AppModel {
    /// Puts a quote into the message to a bot or group, and shows its thread.
    public func quote(_ q: MessageQuote, in chat: String) {
        composerQuote = ComposerQuote(chat: chat, quote: q)
        let shown = selectedBot?.id ?? selectedGroup?.id
        #if os(macOS)
        if shown != chat { open(chat: chat) }
        #else
        filesTarget = nil
        if shown != chat || phoneTab != .bots || phonePath != [.chat(chat)] { open(chat: chat) }
        #endif
    }

    /// A quote on its way to the message field of a thread.
    struct ComposerQuote: Equatable, Sendable {
        var chat: String
        var quote: MessageQuote
        var token = UUID()
    }
}
