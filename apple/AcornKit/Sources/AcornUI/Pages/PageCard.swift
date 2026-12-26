import SwiftUI
#if os(macOS)
import AppKit
#endif

/// The card a bot's turn leaves in the thread when it creates or changes a
/// page. It shows the page as it is now (title, start, "Updated 5 min ago")
/// and opens it.
struct PageCardView: View {
    var item: Item
    var data: PageCardData
    var bot: Bot
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app

    private var live: Page? { store.page(data.pageId) }
    private var deleted: Bool { live == nil && store.deletedPages.contains(data.pageId) }
    private var title: String { live?.title ?? data.title }
    private var excerpt: String { live?.excerpt ?? data.excerpt }
    private var format: PageFormat { live?.format ?? data.format }
    private var newerVersion: Bool { (live?.version ?? data.version) > data.version }

    var body: some View {
        BotRowFrame(bot: bot, showsAvatar: false) {
            Button(action: open) {
                VStack(alignment: .leading, spacing: 8) {
                    HStack(spacing: 8) {
                        SymbolTile(format == .html ? "macwindow" : "doc.richtext", tint: deleted ? AcornColor.inkTertiary : AcornColor.sky)
                        VStack(alignment: .leading, spacing: 1) {
                            Text(title).font(.acornHeadline).foregroundStyle(deleted ? AcornColor.inkTertiary : AcornColor.ink)
                                .strikethrough(deleted).lineLimit(2)
                            Text(status).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).lineLimit(1)
                        }
                        Spacer(minLength: 4)
                        if !deleted {
                            Text("Open").font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.accent)
                        }
                    }
                    if !excerpt.isEmpty && !deleted {
                        Text(excerpt)
                            .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                            .lineLimit(3).multilineTextAlignment(.leading)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(.leading, 36)
                    }
                }
                .padding(12)
                .frame(maxWidth: 460, alignment: .leading)
                .acornSurface(radius: Radius.l)
                .contentShape(RoundedRectangle(cornerRadius: Radius.l, style: .continuous))
            }
            .buttonStyle(.acornTile(Radius.l))
            .disabled(deleted)
            .contextMenu {
                if !deleted {
                    Button("Open", systemImage: "doc.richtext", action: open)
                    #if os(macOS)
                    Button("Open in New Window", systemImage: "macwindow.badge.plus") { app.root.openPageWindow?(data.pageId) }
                    #endif
                }
            }
            .accessibilityLabel("Page \(title), \(status)")
            .accessibilityHint(deleted ? "" : "Opens the page")
        }
    }

    /// "Created" or "Updated", and how long ago the page last changed.
    private var status: String {
        if deleted { return String(localized: "Deleted") }
        let when = (live?.updatedAt ?? item.updatedAt)
        let ago = PageTime.short(when)
        if newerVersion { return String(localized: "Updated \(ago) · changed again later") }
        return data.action == "created" ? String(localized: "Created \(ago)") : String(localized: "Updated \(ago)")
    }

    private func open() {
        #if os(macOS)
        if NSEvent.modifierFlags.contains(.command) {
            app.root.openPageWindow?(data.pageId)
            return
        }
        #endif
        app.open(page: data.pageId)
    }
}

/// "just now", "5 min ago", "2 h ago", "yesterday", then a date.
enum PageTime {
    static func short(_ date: Date, now: Date = Date()) -> String {
        let s = now.timeIntervalSince(date)
        if s < 60 { return String(localized: "just now") }
        if s < 3600 { return String(localized: "\(Int(s / 60)) min ago") }
        if s < 86400 { return String(localized: "\(Int(s / 3600)) h ago") }
        if Calendar.current.isDateInYesterday(date) { return String(localized: "yesterday") }
        let day = Date.FormatStyle.dateTime.day().month(.abbreviated)
        return date.formatted(Calendar.current.isDate(date, equalTo: now, toGranularity: .year) ? day : day.year())
    }
}

/// The id of the Mac window scene that shows one page.
public enum PageWindow {
    public static let id = "page"
}
