import SwiftUI

/// Create a bot (from a template or from scratch).
public struct NewBotSheet: View {
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var draft = BotDraft(avatar: .random())
    @State private var brain: Brain?
    @State private var creating = false
    @State private var created = false
    @State private var error: AcornError?
    @State private var showsPicker = false
    @State private var importing = false

    public init() {}

    private var canCreate: Bool { draft.isReady && !creating }

    public var body: some View {
        sheet
            // The first thing to do with a new bot is to write to it. The
            // field takes the keyboard only when the sheet is gone.
            .onDisappear { if created { app.composerFocusToken += 1 } }
    }

    @ViewBuilder private var sheet: some View {
        #if os(macOS)
        // A plain panel: a NavigationStack toolbar in a Mac sheet draws tinted
        // title and button bars that do not match the app.
        VStack(spacing: 0) {
            HStack {
                Text("New Bot").font(.acornTitle).foregroundStyle(AcornColor.ink)
                Spacer()
            }
            .padding(.horizontal, 24).padding(.top, 20).padding(.bottom, 14)
            Divider()
            form
            Divider()
            HStack(spacing: 10) {
                Spacer()
                Button("Cancel") { dismiss() }.buttonStyle(.acornSecondary(small: true)).keyboardShortcut(.cancelAction)
                Button(creating ? "Creating…" : "Create") { create() }.buttonStyle(.acornPrimary(small: true))
                    .keyboardShortcut(.defaultAction).disabled(!canCreate)
            }
            .padding(.horizontal, 24).padding(.vertical, 14)
        }
        .background(AcornColor.canvas)
        .macSheetFrame(width: 720, height: 700, minWidth: 560, minHeight: 420)
        #else
        NavigationStack {
            form
            .navigationTitle("New Bot")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Create") { create() }.disabled(!canCreate)
                }
            }
        }
        #endif
    }

    private var form: some View {
            ScrollView {
                VStack(alignment: .leading, spacing: 20) {
                    if !store.templates.isEmpty {
                        VStack(alignment: .leading, spacing: 8) {
                            Text("Start from").acornSectionLabel()
                            ScrollView(.horizontal, showsIndicators: false) {
                                HStack(spacing: 10) {
                                    ForEach(store.templates) { t in
                                        Button { Haptics.selection(); withAnimation(Motion.standard) { draft.apply(t) } } label: { TemplateCard(template: t, selected: draft.template?.id == t.id) }.buttonStyle(.acornTile(Radius.l))
                                    }
                                }
                                .padding(.trailing, 28)
                            }
                            // The row runs on to the right: fade it out so the cut card reads as "more".
                            .mask(LinearGradient(stops: [.init(color: .black, location: 0), .init(color: .black, location: 0.93), .init(color: .clear, location: 1)],
                                                 startPoint: .leading, endPoint: .trailing))
                        }
                    }
                    Button("Import a Bot…", systemImage: "square.and.arrow.down") { importing = true }
                        .buttonStyle(.acornSecondary(small: true))
                        .accessibilityHint("Adds a bot from a file that somebody shared")
                        .accessibilityIdentifier("newBot.import")
                        .sheet(isPresented: $importing) { ImportBotSheet(pick: BotFilePick(), done: { dismiss() }) }
                    ViewThatFits(in: .horizontal) {
                        HStack(alignment: .top, spacing: 24) { BlobEditor(avatar: $draft.avatar, size: 110, maker: brain.map { .brain($0) }).frame(width: 300); fields.frame(minWidth: 300) }
                        VStack(spacing: 20) { BlobEditor(avatar: $draft.avatar, size: 110, maker: brain.map { .brain($0) }); fields }
                    }
                    VStack(alignment: .leading, spacing: 6) {
                        Text("Instructions").acornSectionLabel()
                        TextEditor(text: $draft.instructions)
                            .font(.acornBody).scrollContentBackground(.hidden).frame(minHeight: 120).padding(8)
                            .acornField()
                            .overlay(alignment: .topLeading) {
                                if draft.instructions.isEmpty {
                                    Text("Optional. How it should work, what it should focus on, and what it must never do.")
                                        .font(.acornBody).foregroundStyle(AcornColor.inkTertiary)
                                        .padding(.horizontal, 13).padding(.vertical, 8).allowsHitTesting(false)
                                }
                            }
                    }
                    if let error { ErrorMessageView(error) }
                }
                #if os(iOS)
                .padding(20)
                #else
                .padding(24)
                #endif
            }
            .background(AcornColor.page)
            .task {
                await store.loadTemplates()
                if brain == nil {
                    brain = Self.firstBrain(store)
                }
            }
    }

    private var fields: some View {
        VStack(alignment: .leading, spacing: 10) {
            TextField("Name", text: $draft.name, prompt: Text("Name"))
                .textFieldStyle(.plain).font(.acornDisplay(22)).padding(10)
                .acornField()
            TextField("Role", text: $draft.role, prompt: Text("What is it for?"), axis: .vertical)
                .textFieldStyle(.plain).lineLimit(2...3).padding(10)
                .acornField()
            if let brain {
                Button { showsPicker = true } label: { BrainChipLabel(brain: brain) }
                    .buttonStyle(.plain)
                    .popover(isPresented: $showsPicker) {
                        BrainPicker(current: brain) { self.brain = $0 }.presentationCompactAdaptation(.sheet)
                    }
            }
        }
    }

    /// What a new bot starts with, until the user picks another one.
    static func firstBrain(_ store: AcornStore) -> Brain? {
        usualBrain(store.bots) ?? store.readyBrains.first
    }

    /// The brain most of the bots use. (The first bot in the list is the one
    /// that spoke last, and its brain may be one the user only tried out.)
    static func usualBrain(_ bots: [Bot]) -> Brain? {
        var counts: [Brain: Int] = [:]
        for b in bots { counts[b.brain, default: 0] += 1 }
        let best = counts.values.max() ?? 0
        return bots.first { counts[$0.brain] == best }?.brain
    }

    func create() {
        creating = true
        Task {
            do {
                let bot = try await draft.create(in: store, brain: brain)
                Haptics.success()
                app.open(bot: bot.id)
                created = true
                dismiss()
            } catch {
                self.error = AcornError.from(error)
            }
            creating = false
        }
    }
}
