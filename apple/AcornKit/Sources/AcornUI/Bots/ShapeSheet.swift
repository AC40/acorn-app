import SwiftUI

/// The user says what a bot should look like, a brain draws some shapes with
/// the seven tiles, and the user picks one or asks for a change.
struct ShapeSheet: View {
    var avatar: Avatar
    var maker: APIClient.ShapeMaker
    var onPick: (AvatarFigure) -> Void
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var idea = ""
    @State private var change = ""
    @State private var shapes: [AvatarFigure] = []
    @State private var picked: AvatarFigure?
    @State private var work: Task<Void, Never>?
    @State private var error: AcornError?
    @FocusState private var writes: Bool

    /// `shapes`: for pictures of this sheet.
    init(avatar: Avatar, maker: APIClient.ShapeMaker, shapes: [AvatarFigure] = [], onPick: @escaping (AvatarFigure) -> Void) {
        self.avatar = avatar
        self.maker = maker
        self.onPick = onPick
        let now = avatar.ownShape
        _idea = State(initialValue: now?.name ?? shapes.first?.name ?? "")
        _shapes = State(initialValue: shapes.isEmpty ? now.map { [$0] } ?? [] : shapes)
        _picked = State(initialValue: shapes.first ?? now)
    }

    var body: some View {
        SheetScaffold(String(localized: "Create a Shape"), size: CGSize(width: 520, height: 540), confirm: SheetConfirm(String(localized: "Use Shape"), disabled: picked == nil || work != nil) {
            if let picked { onPick(picked) }
            dismiss()
        }) {
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    if let error { ErrorMessageView(error).transition(.reveal) }
                    field(String(localized: "What should it be?"), text: $idea, prompt: Text("A dragon, a mushroom, a snail…"), button: shapes.isEmpty ? String(localized: "Create") : String(localized: "Try Again")) { draw() }
                        .focused($writes)
                    if work != nil { drawingNow } else if !shapes.isEmpty { results }
                    Text("The brain of the bot draws it with the seven tiles. That takes about half a minute and counts as use of the brain. Things with a clear outline work best.")
                        .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true).acornPageNote()
                }
                .padding(20)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .animation(Motion.standard, value: error)
        .animation(Motion.standard, value: shapes)
        .animation(Motion.standard, value: work != nil)
        .onAppear { writes = shapes.isEmpty }
        .onDisappear { work?.cancel() }
    }

    private var drawingNow: some View {
        HStack(spacing: 14) {
            BlobView(avatar: avatar, mood: .thinking).frame(width: 64, height: 64)
            Text("Drawing…").font(.acornBody).foregroundStyle(AcornColor.inkSecondary)
            Spacer(minLength: 8)
            Button("Stop") { stop() }.buttonStyle(.acornSecondary(small: true))
        }
        .frame(minHeight: 120)
        .transition(.pop)
    }

    private var results: some View {
        VStack(alignment: .leading, spacing: 18) {
            HStack(spacing: 10) {
                ForEach(Array(shapes.enumerated()), id: \.element) { i, shape in tile(shape, number: i + 1) }
            }
            .frame(maxWidth: .infinity)
            field(String(localized: "What should be different?"), text: $change, prompt: Text("Bigger wings"), button: String(localized: "Change It")) { draw(from: picked) }
                .disabled(picked == nil)
        }
        .transition(.pop)
    }

    private func tile(_ shape: AvatarFigure, number: Int) -> some View {
        let on = picked == shape
        return Button {
            Haptics.selection()
            picked = shape
        } label: {
            BlobView(avatar: Avatar(colors: avatar.colors, seed: avatar.seed + number, ownShape: shape), breathes: true)
                .frame(maxWidth: 140).padding(10)
                .background(on ? AcornColor.accentSoft : .clear, in: RoundedRectangle(cornerRadius: Radius.l, style: .continuous))
                .acornOutline(radius: Radius.l, stroke: on ? AcornColor.accent : AcornColor.hairline, lineWidth: on ? 1.5 : 1)
                .contentShape(Rectangle())
        }
        .buttonStyle(.acornTile(Radius.l))
        .accessibilityLabel("Shape \(number)")
        .accessibilityAddTraits(on ? .isSelected : [])
    }

    private func field(_ title: String, text: Binding<String>, prompt: Text, button: String, act: @escaping () -> Void) -> some View {
        let ready = !text.wrappedValue.trimmed.isEmpty && work == nil
        return VStack(alignment: .leading, spacing: 8) {
            Text(title).acornSectionLabel()
            HStack(spacing: 10) {
                TextField(title, text: text, prompt: prompt).textFieldStyle(.plain).font(.acornBody).padding(10).acornField()
                    .onSubmit { if ready { act() } }
                Button(button, action: act).buttonStyle(.acornSecondary(small: true)).disabled(!ready)
            }
        }
    }

    private func stop() {
        work?.cancel()
        work = nil
    }

    private func draw(from: AvatarFigure? = nil) {
        let api = store.api, idea = idea.trimmed, change = change.trimmed
        error = nil
        writes = false
        work = Task {
            do {
                let made = try await api.drawShapes(idea, by: maker, from: from, change: from == nil ? nil : change)
                guard !Task.isCancelled else { return }
                // With a change, the shape it came from stays there to go back to.
                shapes = (from.map { [$0] } ?? []) + made.filter { $0 != from }.prefix(from == nil ? 3 : 2)
                picked = from == nil ? made.first : shapes.dropFirst().first ?? from
                self.change = ""
                Haptics.success()
            } catch {
                guard !Task.isCancelled else { return }
                self.error = AcornError.from(error)
            }
            work = nil
        }
    }
}
