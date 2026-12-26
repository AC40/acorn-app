import AcornKit
import SwiftUI

/// The notes of a version: docs/releases/<version>.md, which the build puts
/// into the app (Apps/Shared/ReleaseNotes).
struct ReleaseNotes: Equatable {
    struct Section: Equatable {
        var title: String
        var points: [Point]
    }

    /// "- **Title:** text", or a line without a title.
    struct Point: Equatable {
        var title: String
        var text: String
    }

    var version: String
    var sections: [Section]

    static let current: ReleaseNotes? = {
        guard let url = Bundle.main.url(forResource: DeviceFacts.appVersion, withExtension: "md"), let text = try? String(contentsOf: url, encoding: .utf8) else { return nil }
        return ReleaseNotes(version: DeviceFacts.appVersion, markdown: text)
    }()

    /// Nil when nothing is left for somebody who has the app already: what
    /// stands before the first heading and how to install it are not news.
    init?(version: String, markdown: String) {
        self.version = version
        sections = []
        var inCode = false, isNews = false
        for line in markdown.components(separatedBy: .newlines) {
            let words = line.trimmingCharacters(in: .whitespaces)
            if words.hasPrefix("```") { inCode.toggle(); continue }
            if inCode { continue }
            if words.hasPrefix("## ") {
                let title = String(words.dropFirst(3))
                isNews = !["install", "update"].contains(title.lowercased())
                if isNews { sections.append(Section(title: title, points: [])) }
            } else if isNews, !words.isEmpty {
                let last = sections.count - 1
                if words.hasPrefix("- ") || words.hasPrefix("* ") {
                    sections[last].points.append(Self.point(String(words.dropFirst(2))))
                } else if line.first?.isWhitespace == true, let p = sections[last].points.indices.last {
                    sections[last].points[p].text += " " + words
                } else {
                    sections[last].points.append(Point(title: "", text: words))
                }
            }
        }
        sections.removeAll { $0.points.isEmpty }
        if sections.isEmpty { return nil }
    }

    private static func point(_ line: String) -> Point {
        guard line.hasPrefix("**"), let end = line.dropFirst(2).range(of: "**") else { return Point(title: "", text: line) }
        let title = line[line.index(line.startIndex, offsetBy: 2)..<end.lowerBound]
        let text = line[end.upperBound...].drop { $0 == ":" || $0 == " " }
        // "**All** bots can" is a sentence, not a title.
        guard title.hasSuffix(":") || line[end.upperBound...].hasPrefix(":") || text.isEmpty else { return Point(title: "", text: line) }
        return Point(title: title.hasSuffix(":") ? String(title.dropLast()) : String(title), text: text.prefix(1).uppercased() + text.dropFirst())
    }
}

/// Which version the reader has seen the notes of.
enum WhatsNew {
    static let key = "whatsNew.seen"

    /// The notes come once after an update, and never on a first install.
    /// `updated`: this device used Acorn before, maybe a version without this.
    static func isDue(_ version: String, seen: String?, updated: Bool) -> Bool {
        seen.map { AcornRelease.isNewer(version, than: $0) } ?? updated
    }
}

extension AppModel {
    /// After an update: shows the notes at the first quiet moment.
    func offerWhatsNew(_ notes: ReleaseNotes? = .current, version: String = DeviceFacts.appVersion, defaults: UserDefaults = .standard, pause: Duration = .seconds(2),
                       windowIsFree: () -> Bool = { AppModel.windowIsFree }) async {
        guard WhatsNew.isDue(version, seen: defaults.string(forKey: WhatsNew.key), updated: wasUsedBefore), notes != nil else {
            if defaults.string(forKey: WhatsNew.key).map({ AcornRelease.isNewer(version, than: $0) }) ?? true { defaults.set(version, forKey: WhatsNew.key) }
            return
        }
        // After ten minutes the notes wait for the next start.
        for _ in 0..<300 {
            try? await Task.sleep(for: pause)
            guard !Task.isCancelled else { return }
            guard isQuiet, windowIsFree() else { continue }
            defaults.set(version, forKey: WhatsNew.key)
            showsWhatsNew = true
            return
        }
    }

    /// Nobody is in the middle of something that this model knows of.
    private var isQuiet: Bool {
        store?.hasLoaded == true && !isOnboarding && !isLocked && !showsCommandPalette && !showsWhatsNew && !recordings.isRecording && composerHasDraft?() != true
    }

    /// Acorn is in front, and nothing is open over its window.
    private static var windowIsFree: Bool {
        #if os(macOS)
        return NSApp?.isActive != false && NSApp?.modalWindow == nil && NSApp?.windows.contains { $0.attachedSheet != nil } != true
        #else
        guard let scene = UIApplication.shared.connectedScenes.compactMap({ $0 as? UIWindowScene }).first(where: { $0.activationState == .foregroundActive }) else { return false }
        return !scene.windows.contains { $0.rootViewController?.presentedViewController != nil }
        #endif
    }
}

struct WhatsNewSheet: View {
    var notes: ReleaseNotes? = .current
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        SheetScaffold(String(localized: "What's New"), size: CGSize(width: 540, height: 620), cancelTitle: nil, confirm: SheetConfirm(String(localized: "Done")) { dismiss() }) {
            ScrollView {
                VStack(alignment: .leading, spacing: 20) {
                    if let notes {
                        HStack(spacing: 14) {
                            AcornMark().frame(width: 52, height: 52).accessibilityHidden(true)
                            Text("Acorn \(notes.version)").font(.acornDisplay(26)).foregroundStyle(AcornColor.ink)
                                .accessibilityAddTraits(.isHeader)
                        }
                        ForEach(Array(notes.sections.enumerated()), id: \.offset) { _, s in
                            SettingsGroup(s.title) {
                                ForEach(Array(s.points.enumerated()), id: \.offset) { i, p in
                                    if i > 0 { RowDivider(inset: Space.m) }
                                    point(p)
                                }
                            }
                        }
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(24)
            }
            .background(AcornColor.page)
        }
        .accessibilityIdentifier("whatsNew")
    }

    private func point(_ p: ReleaseNotes.Point) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            if !p.title.isEmpty { Text(p.title).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink) }
            if !p.text.isEmpty {
                Text(Self.inline(p.text)).font(p.title.isEmpty ? .acornBody : .acornCallout)
                    .foregroundStyle(p.title.isEmpty ? AcornColor.ink : AcornColor.inkSecondary).tint(AcornColor.accent)
            }
        }
        .fixedSize(horizontal: false, vertical: true)
        .frame(maxWidth: .infinity, alignment: .leading)
        .groupRow(vertical: 10)
        .accessibilityElement(children: .combine)
    }

    private static func inline(_ text: String) -> AttributedString {
        (try? AttributedString(markdown: text, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace))) ?? AttributedString(text)
    }
}
