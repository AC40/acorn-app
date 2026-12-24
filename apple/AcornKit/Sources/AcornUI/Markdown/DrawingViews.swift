import AcornKit
import SwiftUI

// MARK: - Math

/// The formulas of a text, drawn. Until they are, plain characters stand for them.
struct WithFormulas<Content: View>: View {
    var formulas: [MathText.Formula]
    var size: CGFloat
    var color: Color
    @ViewBuilder var content: ([String: Drawing]) -> Content
    @Environment(\.colorScheme) private var scheme
    @State private var drawn: [String: Drawing] = [:]
    @State private var look: Drawings.Look?

    private struct Ask: Equatable { var texts: [String]; var look: Drawings.Look; var size: CGFloat }

    var body: some View {
        let now = Drawings.Look(scheme)
        let hex = color.hex(dark: now.dark)
        let texts = formulas.map(\.tex)
        content(look == now && texts.allSatisfy({ drawn[$0] != nil }) ? drawn : ready(texts, now, hex))
            .task(id: Ask(texts: texts, look: now, size: size)) {
                var out: [String: Drawing] = [:]
                for tex in Set(texts) {
                    if case .success(let d) = await Drawings.shared.draw(.math(tex, block: false, size: size, color: hex), now) { out[tex] = d }
                    if Task.isCancelled { return }
                }
                look = now
                if out != drawn { drawn = out }
            }
    }

    private func ready(_ texts: [String], _ look: Drawings.Look, _ hex: String) -> [String: Drawing] {
        texts.reduce(into: [:]) { out, tex in
            if case .success(let d)? = Drawings.shared.cached(.math(tex, block: false, size: size, color: hex), look) { out[tex] = d }
        }
    }
}

/// The formula a character of an attributed text stands for.
enum FormulaAttribute: AttributedStringKey {
    typealias Value = MathText.Formula
    static let name = "acorn.formula"
}

enum MathStyle {
    /// Point size of a message font, for the formulas in it.
    static func size(of font: Font) -> CGFloat {
        #if os(macOS)
        ProseBuilder.size(of: font)
        #else
        UIFont.preferredFont(forTextStyle: font == .acornCallout ? .callout : .body).pointSize
        #endif
    }
}

/// A formula on lines of its own.
struct MathBlockView: View {
    var tex: String
    var font: Font
    var color: Color
    @Environment(\.colorScheme) private var scheme
    @State private var result: Result<Drawing, DrawingError>?

    var body: some View {
        let look = Drawings.Look(scheme)
        let job = Drawings.Job.math(tex, block: true, size: MathStyle.size(of: font) * 1.06, color: color.hex(dark: look.dark))
        Group {
            switch Drawings.shared.cached(job, look) ?? result {
            case .success(let d):
                // A wide formula scrolls; it is never made too small to read.
                ScrollView(.horizontal, showsIndicators: false) {
                    d.picture.accessibilityHidden(true).padding(.vertical, 2)
                }
                .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
                .contextMenu {
                    Button("Copy LaTeX", systemImage: "function") { Clipboard.copy(tex) }
                    Button("Copy Picture", systemImage: "photo") { Clipboard.copy(d) }
                }
            case .failure, nil:
                Text(tex).font(.acornMono).foregroundStyle(AcornColor.inkSecondary).selectableText()
                    .fixedSize(horizontal: false, vertical: true).padding(.vertical, 4)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Formula: \(tex)")
        .task(id: [AnyHashable(job), AnyHashable(look)]) { result = await Drawings.shared.draw(job, look) }
    }
}

// MARK: - Mermaid

struct MermaidView: View {
    var source: String
    @Environment(\.colorScheme) private var scheme
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?
    @State private var result: Result<Drawing, DrawingError>?
    @State private var hovering = false
    @State private var large = false

    var body: some View {
        let look = Drawings.Look(scheme)
        let job = Drawings.Job.mermaid(source)
        Group {
            switch Drawings.shared.cached(job, look) ?? result {
            case .success(let d): picture(d)
            case .failure(let e): failed(e)
            case nil:
                ProgressView().controlSize(.small)
                    .frame(maxWidth: .infinity, minHeight: 150)
                    .acornSurface(radius: Radius.m)
                    .accessibilityLabel("Drawing the diagram")
            }
        }
        .task(id: [AnyHashable(job), AnyHashable(look)]) { result = await Drawings.shared.draw(job, look) }
    }

    private func picture(_ d: Drawing) -> some View {
        Button { large = true } label: {
            d.picture.resizable().scaledToFit()
                .frame(maxWidth: d.size.width, maxHeight: min(d.size.height, textScaled(520)))
                .padding(14)
                .frame(maxWidth: .infinity)
                .contentShape(Rectangle())
                .acornSurface(radius: Radius.m)
        }
        .buttonStyle(.plain)
        #if os(macOS)
        .overlay(alignment: .bottomTrailing) {
            if hovering {
                ActionBar {
                    Button { Clipboard.copy(source) } label: { Image(systemName: "doc.on.doc") }.help("Copy the Mermaid text").accessibilityLabel("Copy the Mermaid text")
                    Button { export(d) } label: { Image(systemName: "square.and.arrow.down") }.help("Save the picture").accessibilityLabel("Save the picture")
                    Button { large = true } label: { Image(systemName: "arrow.up.left.and.arrow.down.right") }.help("Open large").accessibilityLabel("Open large")
                }
                .buttonStyle(.acornIcon(size: 24))
                .padding(8)
                .transition(.opacity.animation(Motion.fade))
            }
        }
        .onHover { hovering = $0 }
        #endif
        .contextMenu {
            Button("Open Large", systemImage: "arrow.up.left.and.arrow.down.right") { large = true }
            Button("Copy Picture", systemImage: "photo") { Clipboard.copy(d) }
            Button("Copy Mermaid Text", systemImage: "doc.on.doc") { Clipboard.copy(source) }
            #if os(macOS)
            Button("Save Picture…", systemImage: "square.and.arrow.down") { export(d) }
            #else
            Button("Share Picture…", systemImage: "square.and.arrow.up") { export(d) }
            #endif
        }
        .accessibilityLabel("Diagram. " + source.prefix(400))
        .accessibilityHint("Opens it large")
        .gallery(isPresented: $large) { [GalleryPicture(id: "diagram", name: "Diagram.png", drawing: d)] }
    }

    private func failed(_ e: DrawingError) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            CodeBlockView(code: source, language: nil, label: "mermaid", maxHeight: 320)
            Label("This diagram could not be drawn. " + (e.message.split(separator: "\n").first.map(String.init) ?? ""), systemImage: "exclamationmark.triangle")
                .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).lineLimit(2)
        }
    }

    private func export(_ d: Drawing) {
        guard let png = d.png, let url = try? FileExport.temporaryFile(png, name: "Diagram.png") else { return }
        FileExport.saveOrShare(url)
    }
}

// MARK: - HTML results

/// ```html show: a small result a bot made, in the pages' sandbox.
enum HTMLResult {
    static let maxHeight: CGFloat = 520

    static func isOne(_ language: String?) -> Bool {
        guard let words = language?.lowercased().split(separator: " "), words.count > 1 else { return false }
        return words[0] == "html" && (words[1] == "show" || words[1] == "live")
    }

    /// The chat's colours, for a result that sets none of its own, and as
    /// variables for one that does.
    static func document(_ html: String, _ look: Drawings.Look) -> String {
        func hex(_ c: Color) -> String { c.hex(dark: look.dark, over: AcornColor.surface) }
        let own = html.range(of: #"(?i)(background(-color)?|[^-]color)\s*:"#, options: .regularExpression) != nil
        let style = """
            <style>:root{--text:\(hex(AcornColor.ink));--muted:\(hex(AcornColor.inkSecondary));--background:\(hex(AcornColor.surface));--accent:\(hex(AcornColor.accent));--border:\(AcornColor.ink.hex(dark: look.dark, over: AcornColor.surface, alpha: 0.14))}
            a{color:var(--accent)}body{margin:14px;font:14px/1.45 -apple-system,system-ui,sans-serif;\(own ? "" : "color:var(--text);background:var(--background);")}\(own ? "" : ":root{color-scheme:\(look.dark ? "dark" : "light")}")</style>
            """
        // Without a doctype the body would be as high as the window.
        let whole = html.range(of: "<!doctype", options: .caseInsensitive) == nil ? "<!doctype html>\n" + html : html
        return PageSandbox.withHead(whole, style)
    }

    static let measure = "(() => { const b = document.body, s = getComputedStyle(b); let e = 0; for (const c of b.children) e = Math.max(e, c.getBoundingClientRect().bottom + window.scrollY); return Math.max(e + parseFloat(s.marginBottom || 0) + parseFloat(s.paddingBottom || 0), b.getBoundingClientRect().height + parseFloat(s.marginTop || 0) + parseFloat(s.marginBottom || 0)); })()"
}

struct HTMLResultView: View {
    var html: String
    @Environment(\.colorScheme) private var scheme
    @Environment(\.openURL) private var openURL
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?
    @State private var width: CGFloat = 0
    @State private var result: Result<Drawing, DrawingError>?
    @State private var id = UUID()
    @State private var handle = PageWebHandle()
    @State private var link: URL?
    @State private var large = false
    @State private var liveHeight: CGFloat = 0

    #if os(macOS)
    private static let hint = "Click to use"
    #else
    private static let hint = "Tap to use"
    #endif

    private var live: Bool { focus?.liveResult == id }

    var body: some View {
        let look = Drawings.Look(scheme)
        // Steps of 40 points: a window being resized does not draw anew at each width.
        let w = (width / 40).rounded(.down) * 40
        let job = Drawings.Job.html(html, width: max(w, 200))
        let shown = Drawings.shared.cached(job, look) ?? result
        VStack(alignment: .leading, spacing: 0) {
            if live {
                PageWebView(html: HTMLResult.document(html, look), handle: handle, onLink: follow)
                    .frame(height: max(liveHeight, 60))
            } else {
                switch shown {
                case .success(let d):
                    Button { run(d) } label: {
                        d.picture.resizable().scaledToFit().frame(maxWidth: .infinity, alignment: .leading).contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .help(Self.hint)
                    .accessibilityLabel("Result the bot made. Tap to use it")
                case .failure(let e):
                    Text("This result could not be shown. " + e.message).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).padding(12)
                case nil:
                    ProgressView().controlSize(.small).frame(maxWidth: .infinity, minHeight: 140).accessibilityLabel("Loading the result")
                }
            }
            HStack(spacing: 12) {
                Text(live ? "Running, without network access" : Self.hint).lineLimit(1)
                Spacer(minLength: 0)
                if live { Button("Stop") { focus?.liveResult = nil } }
                Button("Open Large") { focus?.liveResult = nil; large = true }
                Button("Copy HTML") { Clipboard.copy(html) }
            }
            .buttonStyle(.plain)
            .font(.acornMicro).foregroundStyle(AcornColor.inkSecondary)
            .padding(.horizontal, 12)
            #if os(macOS)
            .frame(height: textScaled(26))
            #else
            .frame(minHeight: 38)
            #endif
            .overlay(alignment: .top) { Rectangle().fill(AcornColor.hairline).frame(height: 1) }
        }
        .background(AcornColor.surface)
        .acornClipped(radius: Radius.m)
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
        .task(id: [AnyHashable(job), AnyHashable(look)]) {
            guard width > 0 else { return }
            result = await Drawings.shared.draw(job, look)
        }
        .onDisappear { if live { focus?.liveResult = nil } }
        .sheet(isPresented: $large) { HTMLSheet(html: HTMLResult.document(html, look)) }
        .linkQuestion($link, openURL)
    }

    private func run(_ d: Drawing) {
        liveHeight = d.size.width > 0 ? max(width / d.size.width, 1) * d.size.height : d.size.height
        if let focus { focus.liveResult = id } else { large = true }
    }

    private func follow(_ d: PageSandbox.Decision) { if case .openOutside(let url) = d { link = url } }
}

/// HTML with room, live. Also the preview of an ordinary HTML code block.
struct HTMLSheet: View {
    var html: String
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    @State private var handle = PageWebHandle()
    @State private var link: URL?

    private var web: some View {
        PageWebView(html: html, handle: handle) { if case .openOutside(let url) = $0 { link = url } }
            .linkQuestion($link, openURL)
    }

    var body: some View {
        #if os(macOS)
        VStack(spacing: 0) {
            HStack {
                VStack(alignment: .leading, spacing: 1) {
                    Text("Preview").font(.acornTitle).foregroundStyle(AcornColor.ink)
                    Text("Runs without network access").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                }
                Spacer()
                Button("Done") { dismiss() }.buttonStyle(.acornSecondary(small: true)).keyboardShortcut(.cancelAction)
            }
            .padding(.horizontal, 20).padding(.vertical, 14)
            Divider()
            web
        }
        .background(AcornColor.canvas)
        .macSheetFrame(width: 1100, height: 820, minWidth: 560, minHeight: 360)
        #else
        NavigationStack {
            web.ignoresSafeArea(edges: .bottom)
                .navigationTitle("Preview").navigationBarTitleDisplayMode(.inline)
                .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Done") { dismiss() } } }
        }
        #endif
    }
}

extension View {
    /// A link in HTML a bot wrote opens only after a look at its address.
    func linkQuestion(_ link: Binding<URL?>, _ open: OpenURLAction) -> some View {
        alert("Open this link in your browser?", isPresented: Binding(get: { link.wrappedValue != nil }, set: { if !$0 { link.wrappedValue = nil } }), presenting: link.wrappedValue) { url in
            Button("Open") { open(url) }
            Button("Cancel", role: .cancel) {}
        } message: { Text($0.absoluteString) }
    }
}
