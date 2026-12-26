import SwiftUI
import UniformTypeIdentifiers
import AcornKit

/// A folder, a zip, a SKILL.md or an address that was dropped on the page.
struct SkillPick: Identifiable, Hashable {
    var url: URL
    var id: URL { url }

    init?(_ url: URL) {
        guard Self.fits(url) else { return nil }
        self.url = url
    }

    static let types: [UTType] = [.folder, .zip] + [UTType(filenameExtension: "md")].compactMap { $0 }

    static func fits(_ url: URL) -> Bool {
        guard url.isFileURL else { return url.scheme == "https" }
        return ["zip", "md"].contains(url.pathExtension.lowercased()) || (try? url.resourceValues(forKeys: [.isDirectoryKey]).isDirectory) == true
    }
}

/// What a source holds: which skills, their files to read, and what to know
/// before installing. Nothing is installed until the user says so.
struct SkillReview: View {
    var offer: SkillImport
    /// It is one installed skill, fetched again.
    var updates = false
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var chosen: Set<String>
    @State private var reading: SkillReading?
    @State private var saving = false
    @State private var error: AcornError?

    init(offer: SkillImport, updates: Bool = false) {
        self.offer = offer
        self.updates = updates
        // One skill is what the user asked for; of several they choose.
        let only = offer.skills.count == 1 ? offer.skills.first : nil
        _chosen = State(initialValue: Set([only].compactMap { $0 }.filter { !$0.same }.map(\.name)))
    }

    private var single: Bool { offer.skills.count == 1 }
    private var installTitle: String {
        if saving { return updates ? String(localized: "Updating…") : String(localized: "Installing…") }
        if updates { return String(localized: "Update") }
        return chosen.count > 1 ? String(localized: "Install \(chosen.count) Skills") : String(localized: "Install")
    }

    var body: some View {
        SheetScaffold(updates ? String(localized: "Update $\(offer.skills.first?.name ?? "")") : single ? String(localized: "Install Skill") : String(localized: "Choose Skills"), size: CGSize(width: 600, height: 620),
                      cancelDisabled: saving, confirm: SheetConfirm(installTitle, disabled: chosen.isEmpty || saving, action: install)) {
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 16) {
                    if let error { ErrorMessageView(error) }
                    VStack(alignment: .leading, spacing: 8) {
                        if let origin = offer.origin {
                            Text("From \(origin.label)").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).textSelection(.enabled)
                        }
                        CautionNote(text: String(localized: "Bots follow the instructions of a skill. Only install skills from people you trust."), symbol: "person.fill.questionmark", tint: AcornColor.inkTertiary)
                    }
                    ForEach(offer.skills) { skill in
                        ImportSkillCard(skill: skill, updates: updates, open: single,
                                        chosen: single ? nil : Binding(get: { chosen.contains(skill.name) }, set: { if $0 { chosen.insert(skill.name) } else { chosen.remove(skill.name) } })) {
                            reading = SkillReading(importId: offer.id, skill: skill.name, file: $0)
                        }
                    }
                    if !offer.problems.isEmpty {
                        SettingsGroup(String(localized: "Cannot be installed")) {
                            ForEach(Array(offer.problems.enumerated()), id: \.offset) { i, p in
                                if i > 0 { RowDivider(inset: 12) }
                                SettingsRow(title: p.folder.isEmpty ? String(localized: "The top folder") : p.folder, subtitle: p.reason.capitalizedFirst + ".")
                            }
                        }
                    }
                }
                .padding(20)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .background(AcornColor.page)
        }
        .sheet(item: $reading) { r in
            SkillFileSheet(file: r.file) { try await store.api.skillImportFile(r.importId, skill: r.skill, path: r.file.path) }
        }
        .interactiveDismissDisabled(saving)
        .onDisappear {
            // Not wanted: the server need not keep it. After an install it is gone already.
            Task { [api = store.api, id = offer.id] in try? await api.closeSkillImport(id) }
        }
        .accessibilityIdentifier("skill.review")
    }

    private func install() {
        saving = true
        error = nil
        let names = offer.skills.map(\.name).filter(chosen.contains)
        let replaced = offer.skills.filter { $0.installed && chosen.contains($0.name) }.map(\.name)
        Task {
            do {
                _ = try await store.api.installSkills(offer.id, names: names, replace: replaced)
                await store.refreshSkills()
                Haptics.success()
                dismiss()
            } catch {
                self.error = AcornError.from(error)
                Haptics.error()
            }
            saving = false
        }
    }
}

/// A file of an import that is being read.
struct SkillReading: Identifiable {
    var importId: String
    var skill: String
    var file: SkillFile
    var id: String { skill + "/" + file.path }
}

/// One skill of an import: what it is, what to know before, and its files.
struct ImportSkillCard: View {
    var skill: ImportSkill
    var updates = false
    /// Its files are shown, and stay so.
    var open = false
    /// Nil: there is no choice, it is the only one.
    var chosen: Binding<Bool>?
    var read: (SkillFile) -> Void
    @State private var unfolded = false

    var body: some View {
        SettingsGroup {
            HStack(spacing: Space.m) {
                SymbolTile("sparkles", tint: AcornColor.moss)
                VStack(alignment: .leading, spacing: 2) {
                    Text("$" + skill.name).font(.acornMono.weight(.semibold)).foregroundStyle(AcornColor.ink)
                    FoldingText(skill.description, lines: 3).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    if skill.same { Text("Installed already").font(.acornMicro).foregroundStyle(AcornColor.moss) }
                }
                Spacer(minLength: Space.s)
                if let chosen {
                    Toggle("Install \(skill.name)", isOn: chosen).labelsHidden().toggleStyle(.switch).tint(AcornColor.moss).disabled(skill.same)
                }
            }
            .groupRow(vertical: 12)
            let notes = Self.notes(skill, updates: updates)
            if !notes.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    ForEach(notes, id: \.self) { CautionNote(text: $0) }
                }
                .groupRow(vertical: 0).padding(.bottom, 12)
            }
            RowDivider(inset: 0)
            if open || unfolded { SkillFileRows(files: skill.files, show: read) }
            if !open {
                if unfolded { RowDivider(inset: 12) }
                FoldRow(title: unfolded ? String(localized: "Hide Files") : String(localized: "Show Files"), note: Self.count(skill), inset: 12) {
                    Motion.toggle(opening: !unfolded) { unfolded.toggle() }
                }
            }
        }
    }

    static func count(_ skill: ImportSkill) -> String {
        let files = skill.files.count { $0.change != .removed }
        let all = files == 1 ? String(localized: "1 file") : String(localized: "\(files) files")
        return skill.programs == 0 ? all : all + ", " + (skill.programs == 1 ? String(localized: "1 program") : String(localized: "\(skill.programs) programs"))
    }

    static func notes(_ skill: ImportSkill, updates: Bool) -> [String] {
        guard !skill.same else { return [] }
        var out: [String] = []
        if skill.programs > 0 {
            out.append(skill.programs == 1 ? String(localized: "It has a program. A bot that uses this skill can run it.")
                : String(localized: "It has \(skill.programs) programs. A bot that uses this skill can run them."))
        }
        if skill.edited {
            out.append(String(localized: "You changed this skill after its import. Your changes are replaced."))
        } else if skill.installed && !updates {
            out.append(String(localized: "You have another skill with this name. This one replaces it."))
        }
        if !skill.leftOut.isEmpty {
            let links = skill.leftOut.prefix(5).joined(separator: ", ")
            out.append(String(localized: "Links that lead out of the folder are left out: \(skill.leftOut.count > 5 ? String(localized: "\(links) and \(skill.leftOut.count - 5) more") : links)."))
        }
        return out
    }
}

/// The files of a skill. Programs are marked; a click shows a file.
struct SkillFileRows: View {
    var files: [SkillFile]
    var show: (SkillFile) -> Void
    @State private var all = false
    private static let first = 12

    var body: some View {
        // The instructions first, then what else is there.
        let sorted = files.filter { $0.path == "SKILL.md" } + files.filter { $0.path != "SKILL.md" }
        let shown = all || sorted.count <= Self.first + 2 ? sorted : Array(sorted.prefix(Self.first))
        ForEach(Array(shown.enumerated()), id: \.element.id) { i, file in
            if i > 0 { RowDivider(inset: 12) }
            Button { show(file) } label: { row(file) }.buttonStyle(.acornRow)
        }
        if shown.count < sorted.count {
            RowDivider(inset: 12)
            FoldRow(title: String(localized: "Show \(sorted.count - shown.count) More"), note: hidden(sorted.dropFirst(shown.count)), inset: 12) { Motion.toggle(opening: true) { all = true } }
        }
    }

    /// A program must not hide behind the fold.
    private func hidden(_ rest: ArraySlice<SkillFile>) -> String? {
        let n = rest.count { $0.program }
        return n == 0 ? nil : n == 1 ? String(localized: "1 program") : String(localized: "\(n) programs")
    }

    private func row(_ file: SkillFile) -> some View {
        HStack(spacing: 10) {
            Image(systemName: file.program ? "terminal" : file.text ? "doc.text" : "doc").font(.system(size: 12, weight: .medium))
                .foregroundStyle(file.program ? AcornColor.amber : AcornColor.inkTertiary).frame(width: textScaled(18)).accessibilityHidden(true)
            Text(file.path).font(.acornMono).foregroundStyle(AcornColor.ink).strikethrough(file.change == .removed)
                .lineLimit(2).truncationMode(.middle)
            Spacer(minLength: 8)
            if let mark = Self.mark(file) { Text(mark.0).font(.acornMicro).foregroundStyle(mark.1) }
            if file.program { Text("Program").font(.acornMicro).foregroundStyle(AcornColor.amber) }
            Text(ByteCountFormatter.string(fromByteCount: Int64(file.size), countStyle: .file)).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary).lineLimit(1)
            RowChevron()
        }
        .groupRow(vertical: 9)
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
    }

    static func mark(_ file: SkillFile) -> (String, Color)? {
        switch file.change {
        case .none: nil
        case .added: (String(localized: "New"), AcornColor.moss)
        case .changed: (String(localized: "Changed"), AcornColor.sky)
        case .removed: (String(localized: "Removed"), AcornColor.rust)
        }
    }
}

/// One file of a skill, to read. When it replaces another one, what changes.
struct SkillFileSheet: View {
    var file: SkillFile
    var load: () async throws -> SkillFileText
    @State private var content: Content?
    @State private var error: AcornError?
    @State private var whole = false

    private nonisolated struct Content: Sendable {
        var lines: [String]?
        var changes: TextChanges?
    }
    /// Comparing two longer texts takes too long.
    private nonisolated static let comparedLines = 5000

    var body: some View {
        SheetScaffold((file.path as NSString).lastPathComponent, size: CGSize(width: 680, height: 600), cancelTitle: String(localized: "Done")) {
            Group {
                if let content {
                    if let changes = content.changes, !whole {
                        ScrollView { TextChangesView(changes: changes).padding(20) }
                    } else if let lines = content.lines {
                        text(lines)
                    } else {
                        EmptyStateView(symbol: "doc", title: String(localized: "No text to show"), message: String(localized: "\(file.path) is not a text file, or it is too long to show."))
                    }
                } else if let error {
                    ErrorMessageView(error) { self.error = nil; Task { await read() } }.padding(20).frame(maxHeight: .infinity, alignment: .top)
                } else {
                    SkeletonRows(count: 8, avatar: false).frame(maxHeight: .infinity, alignment: .top)
                }
            }
            .safeAreaBar(edge: .top, spacing: 0) {
                VStack(alignment: .leading, spacing: 8) {
                    if file.path.contains("/") { Text(file.path).font(.acornMono).foregroundStyle(AcornColor.inkTertiary).textSelection(.enabled) }
                    if content?.changes != nil, content?.lines != nil {
                        SegmentedChoice(String(localized: "Show"), selection: $whole, options: [false, true]) { $0 ? String(localized: "Whole File") : String(localized: "Changes") }.frame(maxWidth: 260)
                    }
                }
                .padding(.horizontal, 20).padding(.vertical, 8)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .background(AcornColor.canvas)
        }
        .task { await read() }
    }

    private func text(_ lines: [String]) -> some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 2) {
                ForEach(lines.indices, id: \.self) { i in
                    Text(lines[i].isEmpty ? " " : lines[i]).font(.system(size: 12, design: .monospaced)).foregroundStyle(AcornColor.ink)
                        .textSelection(.enabled)
                        .fixedSize(horizontal: false, vertical: true)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
            .padding(.horizontal, 20).padding(.bottom, 20).padding(.top, 4)
        }
    }

    private func read() async {
        do {
            let t = try await load()
            content = await Task.detached { Self.prepare(t) }.value
        } catch { self.error = AcornError.from(error) }
    }

    private nonisolated static func prepare(_ t: SkillFileText) -> Content {
        func split(_ s: String) -> [String] { s.replacingOccurrences(of: "\r\n", with: "\n").components(separatedBy: "\n") }
        let now = t.text.map(split), old = t.before.map(split)
        guard let old, old != now, old.count <= comparedLines, (now?.count ?? 0) <= comparedLines else { return Content(lines: now) }
        return Content(lines: now, changes: TextChanges(from: t.before ?? "", to: t.text ?? ""))
    }
}

/// In the page of a skill: its files, where it came from, and whether there
/// is a newer version there. It looks only when the user asks.
struct SkillFilesSection: View {
    var skill: Skill
    /// The skill was replaced: read it again.
    var changed: () -> Void
    @Environment(AcornStore.self) private var store
    @State private var reading: SkillFile?
    @State private var checking = false
    @State private var newest = false
    @State private var update: SkillImport?
    @State private var error: AcornError?

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            if let files = skill.files, files.count > 1 {
                SettingsGroup(String(localized: "Files")) { SkillFileRows(files: files) { reading = $0 } }
            }
            if let origin = skill.origin {
                SettingsGroup(String(localized: "Source")) {
                    SettingsRow(title: origin.label, subtitle: newest ? String(localized: "This is the newest version.") : String(localized: "Acorn compares it only when you ask.")) {
                        Button(checking ? "Checking…" : "Check for Update", action: check).buttonStyle(.acornSecondary(small: true)).disabled(checking)
                    }
                }
                if let error { ErrorMessageView(error) }
            }
        }
        .sheet(item: $reading) { f in SkillFileSheet(file: f) { try await store.api.skillFile(skill.name, path: f.path) } }
        .sheet(item: $update, onDismiss: changed) { SkillReview(offer: $0, updates: true) }
    }

    private func check() {
        checking = true
        newest = false
        error = nil
        Task {
            do {
                let found = try await store.api.checkSkillUpdate(skill.name)
                if found.skills.first?.same == true {
                    newest = true
                    try? await store.api.closeSkillImport(found.id)
                } else { update = found }
            } catch { self.error = AcornError.from(error) }
            checking = false
        }
    }
}
