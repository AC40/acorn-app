import SwiftUI
#if os(macOS)
import AppKit
#endif

/// A page to push on iPhone (Library › Pages).
struct PageRoute: Hashable, Identifiable {
    var id: String
}

/// Library › Pages: the pages of all bots, newest change first; search by
/// title, filter by bot.
public struct PagesLibraryView: View {
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    #if os(macOS)
    @Environment(\.openWindow) private var openWindow
    #endif
    @State private var query = ""
    @State private var botFilter: String?
    @State private var loaded = false
    @State private var deleting: Page?

    public init() {}

    /// Bots that have pages, in the order of the bot list.
    private var botsWithPages: [Bot] {
        let ids = Set(store.pages.map(\.botId))
        return store.bots.filter { ids.contains($0.id) }
    }

    private var shown: [Page] {
        let words = query.lowercased().split(whereSeparator: \.isWhitespace).map(String.init)
        return store.pages.filter { p in
            (botFilter == nil || p.botId == botFilter) && words.allSatisfy { p.title.lowercased().contains($0) || p.name.contains($0) }
        }
    }

    public var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: PageMetrics.spacing) {
                PageHeader("Pages", "Documents your bots keep up to date: reports, trackers, plans. Ask a bot for one, like “Make me a page with my open deals and keep it current.”")
                if !store.pages.isEmpty {
                    filters
                }
                list
            }
            .padding(.horizontal, PageMetrics.horizontal)
            .padding(.vertical, PageMetrics.vertical)
            .frame(maxWidth: 760)
            .frame(maxWidth: .infinity, alignment: Alignment(horizontal: PageMetrics.side, vertical: .center))
        }
        .background(AcornColor.canvas)
        .task {
            await store.refreshPages()
            loaded = true
        }
        .refreshable { await store.refreshPages() }
        .confirmationDialog("Delete “\(deleting?.title ?? "")”?", isPresented: Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } }),
                            titleVisibility: .visible, presenting: deleting) { p in
            Button("Delete Page", role: .destructive) {
                Task { do { try await store.deletePage(p.id) } catch { store.report(error) } }
            }
        } message: { _ in
            Text("Its history is deleted too. This cannot be undone, but the bot can make the page again.")
        }
        .navigationTitle("Pages")
        #if os(iOS)
        .searchable(text: $query, prompt: "Find a page")
        .navigationDestination(for: PageRoute.self) { r in PageView(pageId: r.id) }
        #endif
    }

    private var filters: some View {
        HStack(spacing: 8) {
            #if os(macOS)
            SearchField("Find a page", text: $query)
                .accessibilityIdentifier("pages.search")
                .frame(maxWidth: 320)
            #endif
            Menu {
                Picker("Bot", selection: $botFilter) {
                    Text("All bots").tag(String?.none)
                    ForEach(botsWithPages) { b in Text(b.name).tag(Optional(b.id)) }
                }
                .pickerStyle(.inline)
            } label: {
                Chip(store.bot(botFilter)?.name ?? "All bots", icon: "line.3.horizontal.decrease", isOn: botFilter != nil)
            }
            .menuStyle(.button)
            .buttonStyle(.plain)
            .menuIndicator(.hidden)
            .fixedSize()
            .accessibilityLabel("Filter by bot")
            Spacer(minLength: 0)
        }
    }

    @ViewBuilder private var list: some View {
        if store.pages.isEmpty {
            if loaded {
                EmptyStateView(symbol: "doc.richtext", title: "No pages yet",
                               message: "When a bot makes a page, it shows here and as a card in its chat.")
                    .frame(minHeight: 280)
            } else {
                SkeletonRows(count: 3)
            }
        } else if shown.isEmpty {
            Text("No page matches.").font(.acornCallout).foregroundStyle(AcornColor.inkTertiary).padding(.vertical, 20)
        } else {
            VStack(spacing: 0) {
                ForEach(Array(shown.enumerated()), id: \.element.id) { idx, p in
                    if idx > 0 { RowDivider(inset: 52) }
                    row(p)
                }
            }
            .acornSurface()
        }
    }

    @ViewBuilder private func row(_ p: Page) -> some View {
        #if os(iOS)
        NavigationLink(value: PageRoute(id: p.id)) { PageRow(page: p, bot: store.bot(p.botId)) }
            .buttonStyle(.acornRow)
            .contextMenu { Button("Delete…", systemImage: "trash", role: .destructive) { deleting = p } }
        #else
        Button {
            if NSEvent.modifierFlags.contains(.command) { openWindow(id: PageWindow.id, value: p.id) } else { app.open(page: p.id) }
        } label: { PageRow(page: p, bot: store.bot(p.botId)) }
            .buttonStyle(.acornRow)
            .contextMenu {
                Button("Open", systemImage: "doc.richtext") { app.open(page: p.id) }
                Button("Open in New Window", systemImage: "macwindow.badge.plus") { openWindow(id: PageWindow.id, value: p.id) }
                Divider()
                Button("Delete…", systemImage: "trash", role: .destructive) { deleting = p }
            }
        #endif
    }
}

struct PageRow: View {
    var page: Page
    var bot: Bot?

    var body: some View {
        HStack(spacing: 12) {
            SymbolTile(page.format == .html ? "macwindow" : "doc.richtext", tint: AcornColor.sky)
            VStack(alignment: .leading, spacing: 2) {
                Text(page.title).font(.acornBody.weight(.semibold)).foregroundStyle(AcornColor.ink).lineLimit(1)
                Text([bot?.name.isolated, "Updated " + PageTime.short(page.updatedAt)].compactMap { $0 }.joined(separator: " · "))
                    .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).lineLimit(1)
                if !page.excerpt.isEmpty {
                    Text(page.excerpt.replacingOccurrences(of: "\n", with: " · "))
                        .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
                }
            }
            Spacer(minLength: 8)
            RowChevron()
        }
        .padding(.horizontal, 12).padding(.vertical, 10)
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
    }
}

/// The content of a page window (Mac, "Open in New Window").
public struct PageWindowContent: View {
    var pageId: String
    @Environment(AppModel.self) private var app

    public init(pageId: String) { self.pageId = pageId }

    public var body: some View {
        if let store = app.store {
            PageView(pageId: pageId, standalone: true).id(pageId)
                .environment(store)
                .acornThemed()
        } else {
            EmptyStateView(symbol: "doc.richtext", title: "Not connected", message: "Open Acorn and connect to your server.")
        }
    }
}
