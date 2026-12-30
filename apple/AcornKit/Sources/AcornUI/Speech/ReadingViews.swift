import AcornSpeech
import SwiftUI

struct ReadingBar: View {
    var center: SpeechCenter = .shared

    #if os(iOS)
    private static let target: CGFloat = 40
    #else
    private static let target: CGFloat = 30
    #endif

    var body: some View {
        let reader = center.reader
        VStack(spacing: 0) {
            HStack(spacing: 6) {
                Button { reader.toggle() } label: {
                    if reader.phase == .loading { ProgressView().controlSize(.small) } else {
                        Image(systemName: reader.phase == .playing ? "pause.fill" : "play.fill")
                    }
                }
                .buttonStyle(.acornIcon(size: Self.target))
                .disabled(reader.phase == .loading)
                .help(reader.phase == .playing ? "Pause" : "Go on")
                .accessibilityLabel(reader.phase == .playing ? "Pause reading" : "Go on reading")
                .accessibilityIdentifier("reading.toggle")
                VStack(alignment: .leading, spacing: 1) {
                    Text("\(reader.title)'s answer").font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(1)
                    Text(reader.voiceName.isEmpty ? String(localized: "Getting the voice…") : reader.voiceName)
                        .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .accessibilityElement(children: .combine)
                Button { reader.jump(-10) } label: { Image(systemName: "gobackward.10") }
                    .buttonStyle(.acornIcon(size: Self.target))
                    .disabled(reader.phase == .loading)
                    .help("Back 10 seconds")
                    .accessibilityLabel("Back 10 seconds")
                speed
                Button { reader.stop() } label: { Image(systemName: "xmark") }
                    .buttonStyle(.acornIcon(size: Self.target))
                    .help("Stop reading")
                    .accessibilityLabel("Stop reading")
                    .accessibilityIdentifier("reading.stop")
            }
            .padding(.horizontal, 6).padding(.top, 5).padding(.bottom, 4)
            if let note = reader.note {
                Text(note).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(minWidth: 180, maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 12).padding(.bottom, 6)
                    .accessibilityIdentifier("reading.note")
            }
            ProgressView(value: reader.progress)
                .progressViewStyle(.linear).controlSize(.mini).tint(AcornColor.accent)
                .padding(.horizontal, 12).padding(.bottom, 6)
                .accessibilityLabel("Read so far")
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("reading-bar")
    }

    private var speed: some View {
        let reader = center.reader
        return Menu {
            Picker("Speed", selection: Binding(get: { reader.speed }, set: { reader.speed = $0 })) {
                ForEach(SpeechReader.speeds, id: \.self) { s in Text(Self.name(s)).tag(s) }
            }
            .pickerStyle(.inline)
        } label: {
            Text(Self.name(reader.speed)).font(.acornCallout.weight(.medium).monospacedDigit()).foregroundStyle(AcornColor.inkSecondary)
                .frame(minWidth: 40, minHeight: Self.target).contentShape(Rectangle())
        }
        .menuStyle(.button)
        .buttonStyle(.plain)
        .menuIndicator(.hidden)
        .fixedSize()
        .help("Reading speed")
        .accessibilityLabel("Reading speed")
        .accessibilityValue(Self.name(reader.speed))
        .accessibilityIdentifier("reading.speed")
    }

    static func name(_ s: Double) -> String { s.formatted(.number.precision(.fractionLength(0...2))) + "×" }
}

struct ReadingSlot: View {
    @Environment(\.threadTakesCommands) private var isMain
    private let center = SpeechCenter.shared

    var body: some View {
        Group {
            if !isMain {
                EmptyView()
            } else if center.reading != nil {
                ReadingBar(center: center).acornFloating().transition(.reveal)
            } else if center.sampleProblem == nil, let p = center.reader.problem {
                HStack(alignment: .top, spacing: 6) {
                    ErrorMessageView(AcornError(p))
                    Button { center.reader.dismissProblem() } label: { Image(systemName: "xmark") }
                        .buttonStyle(.acornIcon(size: 26)).help("Close").accessibilityLabel("Close")
                }
                .transition(.opacity)
            }
        }
        .threadWidth(beyond: 40)
        .animation(Motion.standard, value: center.reading == nil)
        .animation(Motion.standard, value: center.reader.note)
    }
}

struct ReadAloudButton: View {
    var item: Item
    var bot: Bot
    @Environment(AcornStore.self) private var store
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?
    private let center = SpeechCenter.shared

    private enum Reading { case another, paused, playing }
    private var reading: Reading { center.reading != item.id ? .another : center.reader.phase == .playing ? .playing : .paused }

    static func fits(_ item: Item) -> Bool {
        item.kind == .assistantMessage && item.status != .streaming && item.text?.isEmpty == false
    }

    var body: some View { SteadyItems { button } }

    @ViewBuilder private var button: some View {
        if Self.fits(item), store.has(.voice) || center.reading == item.id {
            let shown = reading, mine = shown != .another, playing = shown == .playing
            Button(playing ? "Pause Reading" : mine ? "Go On Reading" : "Read Aloud", systemImage: playing ? "pause.fill" : "speaker.wave.2") {
                let latest = focus.latest(item)
                guard reading == shown, Self.fits(latest) else { return }
                center.read(latest, bot: bot, store: store)
            }
            .help(playing ? "Pause reading" : "Read aloud")
            .accessibilityIdentifier("message.readAloud")
        }
    }
}

extension AppModel {
    func readLastAnswer() -> Bool {
        let center = SpeechCenter.shared
        if center.reading != nil { center.reader.toggle(); return true }
        guard let store, let chat = selectedBot ?? selectedGroup.map({ store.standIn(for: $0) }) else { return false }
        guard let last = store.thread(for: chat).items.last(where: ReadAloudButton.fits) else {
            notice = Notice(text: String(localized: "No answer to read yet"), symbol: "speaker.wave.2")
            return true
        }
        center.read(last, bot: chat, store: store)
        return true
    }
}
