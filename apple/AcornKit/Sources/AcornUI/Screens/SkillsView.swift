import SwiftUI

/// The skills library: instructions every bot can follow, used with `$name`.
public struct SkillsView: View {
    @Environment(AcornStore.self) private var store
    @State private var showing: Skill?
    @State private var adding = false
    @State private var deleting: Skill?
    @State private var dropped: SkillPick?
    @State private var dropping = false
    @State private var loaded = false
    @State private var error: AcornError?

    public init() {}

    private static let about = String(localized: "Instructions any bot can follow. Type $ and a skill's name in a message to use it, or let a bot pick it when it fits.")

    public var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: PageMetrics.spacing) {
                PageHeader(String(localized: "Skills"), Self.about) {
                    // While there are none, the button stands below, with the explanation.
                    if !store.skills.isEmpty {
                        Button { adding = true } label: { Label("Add Skill", systemImage: "plus") }
                            .buttonStyle(.acornPrimary(small: true))
                    }
                }
                if let error { ErrorMessageView(error) { Task { await load() } } }
                if store.skills.isEmpty {
                    if loaded {
                        EmptyStateView(symbol: "sparkles", title: String(localized: "No skills yet"),
                                       message: String(localized: "Add one from GitHub, a zip or a folder, or paste a SKILL.md.")) {
                            Button("Add Skill") { adding = true }.buttonStyle(.acornPrimary(small: true))
                        }
                        .frame(minHeight: 280)
                    } else if error == nil {
                        SkeletonRows(count: 3)
                    }
                } else {
                    VStack(spacing: 0) {
                        ForEach(Array(store.skills.enumerated()), id: \.element.id) { idx, skill in
                            if idx > 0 { RowDivider(inset: 52) }
                            Button { showing = skill } label: { SkillRow(skill: skill) }.buttonStyle(.acornRow)
                                .contextMenu {
                                    Button("Delete…", systemImage: "trash", role: .destructive) { deleting = skill }
                                }
                                .asksToDelete(skill: skill.name, isPresented: $deleting.holds(skill)) { delete(skill) }
                        }
                    }
                    .acornGroup()
                }
            }
            .padding(.horizontal, PageMetrics.horizontal)
            .padding(.vertical, PageMetrics.vertical)
            .frame(maxWidth: 760)
            .frame(maxWidth: .infinity, alignment: Alignment(horizontal: PageMetrics.side, vertical: .center))
        }
        .background(AcornColor.page)
        .task { await load() }
        .refreshable { await load() }
        .sheet(item: $showing) { skill in SkillDetail(name: skill.name) }
        .sheet(isPresented: $adding) { SkillEditor() }
        .sheet(item: $dropped) { SkillEditor(pick: $0) }
        .overlay { if dropping { ImportDropHint(symbol: "sparkles", text: String(localized: "Drop to look at the skill")) } }
        .dropDestination(for: URL.self) { urls, _ in
            dropped = urls.lazy.compactMap(SkillPick.init).first
            return dropped != nil
        } isTargeted: { dropping = $0 }
        .navigationTitle("Skills")
        #if os(iOS)
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button { adding = true } label: { Label("Add Skill", systemImage: "plus") }
            }
        }
        #endif
    }

    private func load() async {
        do { try await store.loadSkills(); loaded = true; error = nil } catch {
            guard !Task.isCancelled else { return }
            self.error = AcornError.from(error)
        }
    }

    private func delete(_ skill: Skill) {
        Task {
            do { try await store.deleteSkill(skill.name) } catch { store.report(error) }
        }
    }
}

private extension View {
    func asksToDelete(skill name: String, isPresented: Binding<Bool>, delete: @escaping () -> Void) -> some View {
        self.confirmationDialog("Delete $\(name)?", isPresented: isPresented, titleVisibility: .visible) {
            Button("Delete", role: .destructive, action: delete)
        } message: { Text("Bots can no longer use it. Messages that named it stay as they are.") }
    }
}

struct SkillRow: View {
    var skill: Skill

    var body: some View {
        HStack(spacing: 12) {
            SymbolTile("sparkles", tint: AcornColor.moss)
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text("$" + skill.name).font(.acornMono.weight(.semibold)).foregroundStyle(AcornColor.ink).lineLimit(1)
                    if skill.source == .bot {
                        MadeByBotMark()
                    }
                }
                Text(skill.description).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(2)
            }
            Spacer(minLength: 8)
            RowChevron()
        }
        .groupRow(vertical: 10)
        .contentShape(Rectangle())
    }
}

/// One skill: its instructions as rendered markdown, where it lives, delete.
struct SkillDetail: View {
    var name: String
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var skill: Skill?
    @State private var error: AcornError?
    @State private var confirmDelete = false

    var body: some View {
        SheetScaffold("$" + name, size: CGSize(width: 600, height: 620), cancelTitle: String(localized: "Done")) {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    if let error { ErrorMessageView(error) { Task { await load() } } }
                    if let skill {
                        VStack(alignment: .leading, spacing: 6) {
                            Text(skill.description).font(.acornBody).foregroundStyle(AcornColor.inkSecondary)
                                .fixedSize(horizontal: false, vertical: true)
                            HStack(spacing: 6) {
                                Text(skill.source == .bot ? "Made by a bot" : "Added by you")
                                if let d = skill.updatedAt { Text("· changed \(d.formatted(.relative(presentation: .named)))") }
                            }
                            .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                        }
                        RowDivider(inset: 0)
                        MarkdownView(SkillText.body(of: skill.content ?? "")).environment(\.markdownDocument, true)
                        SkillFilesSection(skill: skill) { Task { await load() } }
                        if !skill.path.isEmpty {
                            Text(skill.path).font(.acornMono).foregroundStyle(AcornColor.inkTertiary).textSelection(.enabled)
                        }
                        Button("Delete Skill", role: .destructive) { confirmDelete = true }
                            .buttonStyle(.acornSecondary(small: true, tint: AcornColor.rust))
                            .padding(.top, 4)
                            .asksToDelete(skill: name, isPresented: $confirmDelete) {
                                Task {
                                    do { try await store.deleteSkill(name); dismiss() } catch { self.error = AcornError.from(error) }
                                }
                            }
                    } else if error == nil {
                        SkeletonRows(count: 4)
                    }
                }
                .padding(20)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .background(AcornColor.canvas)
        }
        .task { await load() }
    }

    private func load() async {
        do { skill = try await store.api.skill(name); error = nil } catch { self.error = AcornError.from(error) }
    }
}

/// Add a skill: from an address, from a zip or a folder, or paste the
/// SKILL.md. Of the first two the user sees all files before they install.
struct SkillEditor: View {
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    enum Mode: String, CaseIterable, Identifiable { case url, file, paste; var id: String { rawValue } }
    /// Dropped on the page: it is opened at once.
    var pick: SkillPick?
    @State private var mode: Mode = .url
    @State private var content = ""
    @State private var url = ""
    @State private var choosing = false
    @State private var working = false
    @State private var error: AcornError?
    @State private var offer: SkillImport?

    private var ready: Bool {
        switch mode {
        case .paste: !content.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        case .url: url.trimmingCharacters(in: .whitespaces).lowercased().hasPrefix("https://")
        case .file: true
        }
    }
    private var confirmTitle: String {
        switch mode {
        case .paste: working ? String(localized: "Adding…") : String(localized: "Add")
        case .url: working ? String(localized: "Checking…") : String(localized: "Continue")
        case .file: working ? String(localized: "Checking…") : String(localized: "Choose…")
        }
    }

    var body: some View {
        if let offer { SkillReview(offer: offer) } else { form }
    }

    private var form: some View {
        SheetScaffold(String(localized: "Add Skill"), size: CGSize(width: 600, height: 620), confirm: SheetConfirm(confirmTitle, disabled: !ready || working, action: go)) {
            Form {
                Section {
                    SegmentedChoice(String(localized: "Source"), selection: $mode, options: Mode.allCases) {
                        switch $0 {
                        case .url: String(localized: "Address")
                        case .file: String(localized: "Zip or Folder")
                        case .paste: String(localized: "Paste")
                        }
                    }
                }
                switch mode {
                case .paste:
                    Section {
                        FormTextArea("SKILL.md", text: $content, prompt: SkillText.template, lines: 10...18)
                            .font(.acornMono)
                    } footer: {
                        Text("Starts with a name (lowercase, hyphens) and a description between --- lines, then the instructions.")
                    }
                case .url:
                    Section {
                        TextField("Address", text: $url, prompt: Text("https://github.com/owner/repo"))
                            .autocorrectionDisabled()
                            .onSubmit { if ready, !working { go() } }
                            #if os(iOS)
                            .textInputAutocapitalization(.never)
                            .keyboardType(.URL)
                            #endif
                    } footer: {
                        Text("A repository or a folder on GitHub, a SKILL.md, or a zip. You see all files before anything is installed.")
                    }
                case .file:
                    Section {} footer: {
                        Text("Choose a zip, or the folder with the SKILL.md. You see all files before anything is installed.")
                    }
                }
                if working { Section { ProgressView(mode == .paste ? "Adding the skill" : "Reading the files").controlSize(.small).frame(maxWidth: .infinity) } }
                if let error { Section { ErrorMessageView(error) } }
            }
            .formStyle(.grouped)
        }
        .fileImporter(isPresented: $choosing, allowedContentTypes: SkillPick.types) { result in
            switch result {
            case .success(let file): open(file)
            case .failure(let e): error = AcornError.from(e)
            }
        }
        .task {
            guard let pick, !working, offer == nil else { return }
            if pick.url.isFileURL {
                mode = .file
                open(pick.url)
            } else {
                url = pick.url.absoluteString
                go()
            }
        }
    }

    private func go() {
        switch mode {
        case .file: choosing = true
        case .paste:
            run {
                try await store.addSkill(SkillInput(content: content))
                Haptics.success()
                dismiss()
            }
        case .url:
            let address = url.trimmingCharacters(in: .whitespaces)
            run { offer = try await store.api.openSkillImport(url: address) }
        }
    }

    private func open(_ file: URL) {
        run {
            let scoped = file.startAccessingSecurityScopedResource()
            defer { if scoped { file.stopAccessingSecurityScopedResource() } }
            // The file dialog goes by the type, which another ending can have, too.
            guard SkillPick(file) != nil else {
                throw AcornError(code: "not_a_skill", message: String(localized: "“\(file.lastPathComponent)” is not a skill."), hint: String(localized: "Choose a zip, a folder, or a SKILL.md."))
            }
            if file.pathExtension.lowercased() == "md" {
                content = try String(contentsOf: file, encoding: .utf8)
                mode = .paste
                return
            }
            let zip = try await Task.detached { try FolderZip.data(of: file) }.value
            offer = try await store.api.openSkillImport(zip: zip)
        }
    }

    private func run(_ work: @escaping () async throws -> Void) {
        working = true
        error = nil
        Task {
            do { try await work() } catch {
                self.error = AcornError.from(error)
                Haptics.error()
            }
            working = false
        }
    }
}

enum SkillText {
    static let template = "---\nname: trip-planner\ndescription: Plan a trip with trains, stays and a day-by-day outline.\n---\n\n# Trip planner\n\n1. Ask where and when.\n2. …"

    /// The instructions without the frontmatter, which the page shows above.
    static func body(of content: String) -> String {
        let lines = content.components(separatedBy: "\n")
        guard lines.first?.trimmingCharacters(in: .whitespaces) == "---",
              let end = lines.dropFirst().firstIndex(where: { $0.trimmingCharacters(in: .whitespaces) == "---" }) else { return content }
        return lines[(end + 1)...].joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
    }
}
