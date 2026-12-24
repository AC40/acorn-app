import SwiftUI

/// The skills library: instructions every bot can follow, used with `$name`.
public struct SkillsView: View {
    var embedded: Bool
    @Environment(AcornStore.self) private var store
    @State private var showing: Skill?
    @State private var adding = false
    @State private var loaded = false

    public init(embedded: Bool = false) { self.embedded = embedded }

    private static let about = "Instructions any bot can follow. Type $ and a skill's name in a message to use it, or let a bot pick it when it fits."

    public var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: PageMetrics.spacing) {
                if embedded {
                    Text(Self.about).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                } else {
                    PageHeader("Skills", Self.about) {
                        // While there are none, the button stands below, with the explanation.
                        if !store.skills.isEmpty {
                            Button { adding = true } label: { Label("Add Skill", systemImage: "plus") }
                                .buttonStyle(.acornPrimary(small: true))
                        }
                    }
                }
                if store.skills.isEmpty {
                    if loaded {
                        EmptyStateView(symbol: "sparkles", title: "No skills yet",
                                       message: "Paste a SKILL.md or the address of one, like a skill folder on GitHub.") {
                            Button("Add Skill") { adding = true }.buttonStyle(.acornPrimary(small: true))
                        }
                        .frame(minHeight: 280)
                    } else {
                        SkeletonRows(count: 3)
                    }
                } else {
                    VStack(spacing: 0) {
                        ForEach(Array(store.skills.enumerated()), id: \.element.id) { idx, skill in
                            if idx > 0 { RowDivider(inset: 52) }
                            Button { showing = skill } label: { SkillRow(skill: skill) }.buttonStyle(.acornRow)
                                .contextMenu {
                                    Button("Delete", systemImage: "trash", role: .destructive) {
                                        Task { do { try await store.deleteSkill(skill.name) } catch { store.report(error) } }
                                    }
                                }
                        }
                    }
                    .acornSurface()
                    if embedded {
                        Button { adding = true } label: { Label("Add Skill", systemImage: "plus") }
                            .buttonStyle(.acornSecondary(small: true))
                    }
                }
            }
            .padding(.horizontal, embedded ? 0 : PageMetrics.horizontal)
            .padding(.vertical, embedded ? 0 : PageMetrics.vertical)
            .frame(maxWidth: 760)
            .frame(maxWidth: .infinity)
        }
        .scrollDisabled(embedded)
        .background(embedded ? .clear : AcornColor.canvas)
        .task {
            await store.refreshSkills()
            loaded = true
        }
        .refreshable { await store.refreshSkills() }
        .sheet(item: $showing) { skill in SkillDetail(name: skill.name) }
        .sheet(isPresented: $adding) { SkillEditor() }
        .navigationTitle("Skills")
        #if os(iOS)
        .toolbar {
            if !embedded {
                ToolbarItem(placement: .primaryAction) {
                    Button { adding = true } label: { Label("Add Skill", systemImage: "plus") }
                }
            }
        }
        #endif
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
        .padding(.horizontal, 12).padding(.vertical, 10)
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
        SheetScaffold("$" + name, size: CGSize(width: 600, height: 620), cancelTitle: "Done") {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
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
                        if !skill.path.isEmpty {
                            Text(skill.path).font(.acornMono).foregroundStyle(AcornColor.inkTertiary).textSelection(.enabled)
                        }
                        Button("Delete Skill", role: .destructive) { confirmDelete = true }
                            .buttonStyle(.acornSecondary(small: true, tint: AcornColor.rust))
                            .padding(.top, 4)
                    } else if let error {
                        ErrorMessageView(error) { Task { await load() } }
                    } else {
                        SkeletonRows(count: 4)
                    }
                }
                .padding(20)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .background(AcornColor.canvas)
        }
        .task { await load() }
        .confirmationDialog("Delete $\(name)?", isPresented: $confirmDelete, titleVisibility: .visible) {
            Button("Delete", role: .destructive) {
                Task {
                    do { try await store.deleteSkill(name); dismiss() } catch { self.error = AcornError.from(error) }
                }
            }
        } message: { Text("Bots can no longer use it. Messages that named it stay as they are.") }
    }

    private func load() async {
        do { skill = try await store.skillDetail(name); error = nil } catch { self.error = AcornError.from(error) }
    }
}

/// Add a skill: paste the SKILL.md, or give the address of one.
struct SkillEditor: View {
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    enum Mode: String, CaseIterable, Identifiable { case paste, url; var id: String { rawValue } }
    @State private var mode: Mode = .paste
    @State private var content = ""
    @State private var url = ""
    @State private var saving = false
    @State private var error: AcornError?

    private var ready: Bool {
        mode == .paste ? !content.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            : url.trimmingCharacters(in: .whitespaces).lowercased().hasPrefix("https://")
    }

    var body: some View {
        SheetScaffold("Add Skill", size: CGSize(width: 560, height: 560), confirm: SheetConfirm(saving ? "Adding…" : "Add", disabled: !ready || saving, action: save)) {
            Form {
                Section {
                    SegmentedChoice("Source", selection: $mode, options: [Mode.paste, .url]) { $0 == .url ? "From an address" : "Paste SKILL.md" }
                }
                if mode == .paste {
                    Section {
                        FormTextArea("SKILL.md", text: $content, prompt: SkillText.template, lines: 10...18)
                            .font(.acornMono)
                    } footer: {
                        Text("Starts with a name (lowercase, hyphens) and a description between --- lines, then the instructions.")
                    }
                } else {
                    Section {
                        TextField("Address", text: $url, prompt: Text("https://github.com/owner/repo/tree/main/skills/name"))
                            .autocorrectionDisabled()
                            #if os(iOS)
                            .textInputAutocapitalization(.never)
                            .keyboardType(.URL)
                            #endif
                    } footer: {
                        Text("A SKILL.md file or a skill folder on GitHub. Only the SKILL.md is fetched.")
                    }
                }
                if let error { Section { ErrorMessageView(error) } }
            }
            .formStyle(.grouped)
        }
    }

    private func save() {
        saving = true
        error = nil
        let input = mode == .paste ? SkillInput(content: content) : SkillInput(url: url.trimmingCharacters(in: .whitespaces))
        Task {
            do {
                try await store.addSkill(input)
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
