import AcornSpeech
import SwiftUI

/// Above the message field while an answer is read aloud: who, which voice,
/// pause, back, speed, stop.
struct ReadingBar: View {
    var center: SpeechCenter = .shared

    /// A finger needs more room than a pointer.
    #if os(iOS)
    private static let target: CGFloat = 40
    #else
    private static let target: CGFloat = 30
    #endif

    /// Something to show: an answer that is read, or why that failed.
    static func isShown(_ center: SpeechCenter) -> Bool { center.reading != nil }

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
                    Text(reader.voiceName.isEmpty ? "Getting the voice…" : reader.voiceName)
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
                    // The least width: see `ErrorMessageView`.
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

/// The player, or why an answer could not be read. In every chat, so that a
/// voice can always be stopped where the user is.
struct ReadingSlot: View {
    @Environment(\.threadTakesCommands) private var isMain
    private let center = SpeechCenter.shared

    var body: some View {
        Group {
            if !isMain {
                EmptyView()
            } else if ReadingBar.isShown(center) {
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
        .animation(Motion.gentle(Motion.standard), value: center.reading == nil)
        .animation(Motion.gentle(Motion.standard), value: center.reader.note)
    }
}

/// "Read Aloud" for an answer: a row in its menu, an icon in its bar. Its own
/// view, so that a player that starts draws this and not every message.
struct ReadAloudButton: View {
    var item: Item
    var bot: Bot
    @Environment(AcornStore.self) private var store
    private let center = SpeechCenter.shared

    static func fits(_ item: Item) -> Bool {
        item.kind == .assistantMessage && item.status != .streaming && item.text?.isEmpty == false
    }

    var body: some View {
        if Self.fits(item), store.has(.voice) || center.reading == item.id {
            let mine = center.reading == item.id
            let playing = mine && center.reader.phase == .playing
            Button(playing ? "Pause Reading" : mine ? "Go On Reading" : "Read Aloud", systemImage: playing ? "pause.fill" : "speaker.wave.2") {
                center.read(item, bot: bot, store: store)
            }
            .help(playing ? "Pause reading" : "Read aloud")
            .accessibilityIdentifier("message.readAloud")
        }
    }
}

extension AppModel {
    /// Reads the last answer of the open chat, or pauses and goes on.
    func readLastAnswer() -> Bool {
        let center = SpeechCenter.shared
        if center.reading != nil { center.reader.toggle(); return true }
        guard let store, let chat = selectedBot ?? selectedGroup.map({ store.standIn(for: $0) }) else { return false }
        guard let last = store.thread(for: chat).items.last(where: ReadAloudButton.fits) else {
            notice = Notice(text: "No answer to read yet", symbol: "speaker.wave.2")
            return true
        }
        center.read(last, bot: chat, store: store)
        return true
    }
}
