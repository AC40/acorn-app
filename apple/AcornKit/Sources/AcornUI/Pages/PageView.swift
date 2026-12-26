import SwiftUI

/// One page: Markdown drawn natively, HTML in a sandboxed web view. It
/// reloads when the bot changes the page. History with Restore, export
/// (Markdown or HTML file, PDF), delete.
public struct PageView: View {
    var pageId: String
    /// Shown in a window of its own (Mac) or full screen (iPhone): no Back.
    var standalone: Bool
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    #if os(macOS)
    @Environment(\.openWindow) private var openWindow
    #endif
    @State private var page: Page?
    @State private var error: AcornError?
    @State private var gone = false
    @State private var showsHistory = false
    @State private var confirmDelete = false
    @State private var prompt: LinkPrompt?
    @State private var handle = PageWebHandle()
    @State private var data: PageDataContext?

    public init(pageId: String, standalone: Bool = false) {
        self.pageId = pageId
        self.standalone = standalone
    }

    private var live: Page? { store.page(pageId) }
    private var bot: Bot? { store.bot(page?.botId ?? live?.botId) }

    public var body: some View {
        VStack(spacing: 0) {
            #if os(macOS)
            header
            RowDivider(inset: 0)
            #endif
            if !gone, let problem = data?.data.problem {
                DataNote(symbol: "exclamationmark.triangle", text: problem).padding(.horizontal, 16).padding(.vertical, 10)
            }
            content
                .safeAreaInset(edge: .top, spacing: 0) { staleNote }
                .modifier(PageDataHost(context: data, pageTitle: page?.title ?? String(localized: "Page")))
        }
        .background(AcornColor.canvas)
        .task(id: data?.data.pageId) { await data?.data.start() }
        // A new version (page.updated) loads at once; the place is kept.
        .task(id: live?.version ?? -1) { await load() }
        .onChange(of: store.deletedPages.contains(pageId)) { _, now in if now { gone = true } }
        .sheet(isPresented: $showsHistory) {
            PageHistorySheet(pageId: pageId, current: page?.version ?? 0, botName: bot?.name ?? String(localized: "the bot"))
                .environment(store)
        }
        .alert(prompt?.title ?? "", isPresented: Binding(get: { prompt != nil }, set: { if !$0 { prompt = nil } }), presenting: prompt) { p in
            Button(p.confirm) { run(p) }
            Button("Cancel", role: .cancel) {}
        } message: { p in
            Text(p.message)
        }
        .navigationTitle(page?.title ?? live?.title ?? String(localized: "Page"))
        #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if standalone {
                ToolbarItem(placement: .cancellationAction) { Button("Done") { dismiss() } }
            }
            ToolbarItem(placement: .primaryAction) { actionsMenu }
        }
        #endif
        .accessibilityIdentifier("page.view")
    }

    // MARK: Header (Mac)

    #if os(macOS)
    private var header: some View {
        HStack(spacing: 10) {
            if !standalone {
                Button { goBack() } label: {
                    Image(systemName: "chevron.left").font(.system(size: 12, weight: .semibold)).frame(width: 26, height: 26).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .foregroundStyle(AcornColor.inkSecondary)
                .help(backLabel)
                .accessibilityLabel(backLabel)
            }
            if let bot {
                BlobView(avatar: bot.avatar, mood: .idle, animated: false).frame(width: 22, height: 22)
            }
            VStack(alignment: .leading, spacing: 1) {
                Text(page?.title ?? live?.title ?? String(localized: "Page")).font(.acornHeadline).foregroundStyle(AcornColor.ink).lineLimit(1)
                Text(subtitle).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).lineLimit(1)
            }
            Spacer(minLength: 8)
            Button { showsHistory = true } label: { Label("History", systemImage: "clock.arrow.circlepath") }
                .buttonStyle(.acornSecondary(small: true))
                .disabled(page == nil)
                .help("Earlier versions")
            actionsMenu
        }
        .padding(.horizontal, 16).padding(.vertical, 9)
    }

    private var backLabel: String {
        switch app.pageReturn {
        case .bot(let id)?: return String(localized: "Back to \(store.bot(id)?.name ?? String(localized: "the bot"))")
        case .library(.pages)?: return String(localized: "Back to Pages")
        default: return String(localized: "Back")
        }
    }

    private func goBack() {
        let target = app.pageReturn ?? .library(.pages)
        app.pageReturn = nil
        app.selection = target
    }
    #endif

    private var subtitle: String {
        guard let p = page ?? live else { return "" }
        var parts: [String] = []
        if let bot { parts.append(bot.name.isolated) }
        if let at = data?.data.changedAt, at > p.updatedAt {
            parts.append(String(localized: "Updated \(PageTime.short(at))"))
        } else {
            parts.append(p.updatedBy == "user" ? String(localized: "Restored \(PageTime.short(p.updatedAt))") : String(localized: "Updated \(PageTime.short(p.updatedAt))"))
        }
        parts.append(String(localized: "version \(p.version)"))
        return parts.joined(separator: " · ")
    }

    private var actionsMenu: some View {
        Menu {
            #if os(iOS)
            Button("History", systemImage: "clock.arrow.circlepath") { showsHistory = true }
            #endif
            if let p = page {
                Section(exportTitle) {
                    Button(p.format == .html ? "HTML File" : "Markdown File", systemImage: "doc") { export(.source) }
                    Button("PDF", systemImage: "doc.richtext") { export(.pdf) }
                }
            }
            if let data { PageDataMenu(context: data) }
            #if os(macOS)
            if !standalone {
                Button("Open in New Window", systemImage: "macwindow.badge.plus") { openWindow(id: PageWindow.id, value: pageId) }
            }
            #endif
            if store.maySetUp {
                Divider()
                Button("Delete Page…", systemImage: "trash", role: .destructive) { confirmDelete = true }
            }
        } label: {
            #if os(macOS)
            Image(systemName: "ellipsis").font(.system(size: 14))
            #else
            Image(systemName: "square.and.arrow.up")
            #endif
        }
        .menuIndicator(.hidden)
        .fixedSize()
        .disabled(page == nil)
        .accessibilityLabel("Page actions")
        .help("Export, delete")
        .confirmationDialog("Delete this page?", isPresented: $confirmDelete, titleVisibility: .visible) {
            Button("Delete Page", role: .destructive) { delete() }
        } message: {
            Text("Its history is deleted too. This cannot be undone, but the bot can make the page again.")
        }
    }

    private var exportTitle: String {
        #if os(macOS)
        String(localized: "Save As")
        #else
        String(localized: "Share As")
        #endif
    }

    // MARK: Content

    @ViewBuilder private var content: some View {
        if gone {
            EmptyStateView(symbol: "doc.badge.ellipsis", title: String(localized: "This page was deleted"), message: String(localized: "Its bot or you deleted it. The bot can make it again."))
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        } else if let page, let text = page.content {
            switch page.format {
            case .html:
                PageWebView(html: text, handle: handle, bridge: data?.bridge) { decision in ask(decision) }
                    // One web view for one page: its scripts keep the bridge they began with.
                    .id(pageId)
                    .accessibilityLabel("Page \(page.title)")
            default:
                ScrollView {
                    MarkdownView(text)
                        .environment(\.markdownDocument, true)
                        .textSelection(.enabled)
                        .padding(.horizontal, PageMetrics.horizontal)
                        .padding(.vertical, 22)
                        .frame(maxWidth: 760, alignment: .leading)
                        .frame(maxWidth: .infinity)
                }
                .environment(\.openURL, OpenURLAction { url in
                    switch PageSandbox.decide(url) {
                    case .send(let t): ask(.send(t)); return .handled
                    case .openOutside: return .systemAction
                    default: return .discarded
                    }
                })
            }
        } else if let error {
            ErrorMessageView(error, retry: { Task { await load() } })
                .padding(24)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        } else {
            SkeletonRows(count: 4).padding(24).frame(maxWidth: 760).frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        }
    }

    /// Over the version from before, when the newest one did not come. It has a
    /// place of its own: a notice there may hold a change that was not saved.
    @ViewBuilder private var staleNote: some View {
        if let error, page?.content != nil, !gone {
            ErrorMessageView(AcornError(code: error.code, message: String(localized: "The newest version of this page could not be loaded."), hint: error.message),
                             retry: { Task { await load() } })
                .padding(.horizontal, 16).padding(.vertical, 10)
                .background(AcornColor.canvas)
        }
    }

    // MARK: Actions

    private func load() async {
        // Never the data of the page that was shown here before.
        if data?.data.pageId != pageId { data = PageDataContext(pageId: pageId, store: store) }
        do {
            page = try await store.loadPage(pageId)
            error = nil
        } catch let e as AcornError where e.status == 404 {
            gone = true
        } catch {
            let e = AcornError.from(error)
            // The list says a newer version came, and this is read again.
            if e.code != "cancelled" { self.error = e }
        }
    }

    struct LinkPrompt: Identifiable {
        var decision: PageSandbox.Decision
        var title: String
        var message: String
        var confirm: String
        var id: String { title + message }
    }

    private func ask(_ decision: PageSandbox.Decision) {
        switch decision {
        case .openOutside(let url):
            prompt = LinkPrompt(decision: decision, title: String(localized: "Open this link in your browser?"), message: url.absoluteString, confirm: String(localized: "Open"))
        case .send(let text):
            prompt = LinkPrompt(decision: decision, title: String(localized: "Send this to \(bot?.name ?? String(localized: "the bot"))?"), message: text, confirm: String(localized: "Send"))
        case .allow, .block:
            break
        }
    }

    private func run(_ p: LinkPrompt) {
        switch p.decision {
        case .openOutside(let url):
            openURL(url)
        case .send(let text):
            guard let bot else { return }
            // Through the outbox, so that a lost connection loses nothing.
            do { try store.thread(for: bot).post(MessageDraft(text: text)) } catch { return store.report(error) }
            Haptics.tap()
            data?.data.notice = PageDataNotice(.info, String(localized: "On its way to \(bot.name)"))
        default:
            break
        }
    }

    private enum ExportKind { case source, pdf }

    private func export(_ kind: ExportKind) {
        guard let page, let text = page.content else { return }
        let base = page.name.isEmpty ? "page" : page.name
        Task {
            do {
                let url: URL
                await data?.loadAll()
                switch kind {
                case .source:
                    let tables = data?.data.liveTables.compactMap { data?.exportTable($0.id) } ?? []
                    let text = page.format == .html ? PageExport.html(text, tables: tables) : PageExport.markdown(text) { data?.exportTable($0) }
                    url = try FileExport.temporaryFile(Data(text.utf8), name: base + "." + page.format.fileExtension)
                case .pdf:
                    let data = page.format == .html ? try await handle.pdf() : try PagePDF.markdown(text, data: data)
                    url = try FileExport.temporaryFile(data, name: base + ".pdf")
                }
                try await FileExport.saveOrShare(url)
            } catch { store.report(error) }
        }
    }

    private func delete() {
        Task {
            do {
                try await store.deletePage(pageId)
                #if os(macOS)
                if standalone { dismiss() } else { goBack() }
                #else
                dismiss()
                #endif
            } catch { store.report(error) }
        }
    }
}

/// A Markdown page as a PDF: one long page at the width of a letter page.
@MainActor
enum PagePDF {
    static func markdown(_ text: String, data: PageDataContext? = nil) throws -> Data {
        let view = MarkdownView(text)
            .environment(\.markdownDocument, true)
            .environment(data)
            .environment(\.onPaper, true)
            .padding(36)
            .frame(width: 612, alignment: .leading)
            .background(Color.white)
            .environment(\.colorScheme, .light)
        let renderer = ImageRenderer(content: view)
        let out = NSMutableData()
        var failed = false
        renderer.render { size, draw in
            var box = CGRect(origin: .zero, size: size)
            guard let consumer = CGDataConsumer(data: out as CFMutableData), let ctx = CGContext(consumer: consumer, mediaBox: &box, nil) else {
                failed = true
                return
            }
            ctx.beginPDFPage(nil)
            draw(ctx)
            ctx.endPDFPage()
            ctx.closePDF()
        }
        if failed || out.length == 0 { throw AcornError(code: "pdf_failed", message: String(localized: "The PDF could not be made.")) }
        return out as Data
    }
}

/// The kept versions of a page, newest first, with Restore.
struct PageHistorySheet: View {
    var pageId: String
    var current: Int
    var botName: String
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var versions: [PageVersion]?
    @State private var error: AcornError?
    @State private var preview: PageVersion?
    @State private var restoring: Int?

    var body: some View {
        SheetScaffold(String(localized: "History"), size: CGSize(width: 520, height: 560), cancelTitle: String(localized: "Done")) {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    Text("The last 20 versions are kept. Restoring one makes it the newest version; \(botName) sees the page as restored. The data in its tables stays as it is now.")
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                    if let versions {
                        VStack(spacing: 0) {
                            ForEach(Array(versions.enumerated()), id: \.element.id) { idx, v in
                                if idx > 0 { RowDivider(inset: 12) }
                                row(v)
                            }
                        }
                        .acornSurface()
                    } else if let error {
                        ErrorMessageView(error, retry: { Task { await load() } })
                    } else {
                        SkeletonRows(count: 4)
                    }
                }
                .padding(20)
            }
        }
        .task { await load() }
        .sheet(item: $preview) { v in PageVersionPreview(pageId: pageId, version: v).environment(store) }
    }

    private func row(_ v: PageVersion) -> some View {
        HStack(spacing: 10) {
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text("Version \(v.version)").font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink)
                    if v.version == current { Chip(String(localized: "Current")) }
                }
                Text(detail(v)).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).lineLimit(1)
            }
            Spacer(minLength: 6)
            Button(String(localized: "View (look at)", defaultValue: "View")) { preview = v }.buttonStyle(.acornSecondary(small: true))
            if v.version != current {
                Button {
                    restore(v)
                } label: {
                    if restoring == v.version { ProgressView().controlSize(.small) } else { Text("Restore") }
                }
                .buttonStyle(.acornSecondary(small: true))
                .disabled(restoring != nil)
            }
        }
        .groupRow(vertical: 9)
    }

    private func detail(_ v: PageVersion) -> String {
        var parts = [PageTime.short(v.createdAt)]
        if let from = v.restoredFrom { parts.append(String(localized: "restored from version \(from)")) } else if v.source == "update" { parts.append(String(localized: "changed in part")) }
        parts.append(ByteCountFormatter.string(fromByteCount: Int64(v.size), countStyle: .file))
        return parts.joined(separator: " · ")
    }

    private func load() async {
        do { versions = try await store.api.pageVersions(pageId); error = nil } catch { self.error = AcornError.from(error) }
    }

    private func restore(_ v: PageVersion) {
        restoring = v.version
        Task {
            defer { restoring = nil }
            do {
                try await store.restorePage(pageId, version: v.version)
                dismiss()
            } catch { store.report(error) }
        }
    }
}

/// One earlier version, read only.
struct PageVersionPreview: View {
    var pageId: String
    var version: PageVersion
    @Environment(AcornStore.self) private var store
    @State private var full: PageVersion?
    @State private var error: AcornError?
    @State private var handle = PageWebHandle()
    @State private var data: PageDataContext?

    var body: some View {
        SheetScaffold(String(localized: "Version \(version.version)"), size: CGSize(width: 720, height: 640), cancelTitle: String(localized: "Done")) {
            Group {
                if let full, let text = full.content {
                    if full.format == .html {
                        PageWebView(html: preview(text), handle: handle) { _ in }
                    } else {
                        ScrollView {
                            MarkdownView(text).environment(\.markdownDocument, true).textSelection(.enabled).padding(20)
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                    }
                } else if let error {
                    ErrorMessageView(error, retry: { Task { await load() } }).padding(20)
                        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
                } else {
                    ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
                }
            }
        }
        .environment(data)
        .task { await load() }
        .onDisappear { data?.data.stop() }
    }

    private func load() async {
        error = nil
        // The tables show what is in them now; nothing can be changed here.
        // Kept before it starts, so that a sheet closed early stops it too.
        let context = data ?? PageDataContext(pageId: pageId, store: store, readOnly: true)
        data = context
        await context.data.start()
        if version.format == .html { await context.loadAll() }
        do { full = try await store.api.pageVersion(pageId, version: version.version) } catch { self.error = AcornError.from(error) }
    }

    private func preview(_ html: String) -> String {
        PageExport.html(html, tables: data?.data.liveTables.compactMap { data?.exportTable($0.id) } ?? [])
    }
}
