import AcornKit
import AcornUI
import AcornVoice
import SwiftUI
import UniformTypeIdentifiers

extension View {
    /// Plugs AcornVoice into AcornUI's voice button (`voiceModeView`).
    func acornVoiceMode() -> some View {
        environment(\.voiceModeView) { context in AnyView(VoiceModeHost(context: context)) }
    }
}

/// Voice mode for one bot: AcornVoice's `VoiceModeView` on a LiveKit room.
/// The server opens the room (`POST /api/threads/{id}/voice`); its voice
/// worker hears the user (ElevenLabs Scribe), sends each turn to the bot as a
/// voice message, and speaks the reply (ElevenLabs).
struct VoiceModeHost: View {
    let context: VoiceModeContext
    @State private var session: VoiceSession
    @State private var showsMemoPicker = false
    @State private var sendingMemo = false
    @State private var memoError: String?

    init(context: VoiceModeContext) {
        self.context = context
        _session = State(initialValue: VoiceSession(connection: .acorn(api: context.store.api, thread: context.bot.threadId)))
    }

    var body: some View {
        VoiceModeView(session: session, botName: context.bot.name,
                      colors: context.bot.avatar.paletteColors, seed: context.bot.avatar.seed, shape: context.bot.avatar.shape) {
            context.dismiss()
        }
        // Top right, level with the name: at the bottom left it sat on the
        // mute button and the error card.
        .overlay(alignment: .topTrailing) { memoButton }
        // Between the name and the controls: what waits for a decision.
        .overlay {
            CallApprovals(store: context.store, bot: context.bot)
                .padding(.top, 104).padding(.bottom, 148).padding(.horizontal, 16)
        }
        .onAppear { SpeechCenter.shared.quiet() }
        .overlay(alignment: .top) {
            if let memoError {
                Text(memoError)
                    .font(.acornCaption).foregroundStyle(.white)
                    .padding(.horizontal, 14).padding(.vertical, 8)
                    .background(.red.opacity(0.75), in: Capsule())
                    .padding(.top, 120).padding(.horizontal, 24)
                    .onTapGesture { self.memoError = nil }
                    .accessibilityIdentifier("voice.memoError")
            }
        }
        .fileImporter(isPresented: $showsMemoPicker, allowedContentTypes: [.audio]) { result in
            guard case .success(let url) = result else { return }
            sendMemo(url)
        }
    }

    /// Sends a recorded voice memo (an audio file) instead of speaking live.
    private var memoButton: some View {
        Button { showsMemoPicker = true } label: {
            Image(systemName: sendingMemo ? "ellipsis" : "waveform.badge.plus")
                .font(.system(size: 17, weight: .medium))
                .foregroundStyle(.white.opacity(0.85))
                .frame(width: 44, height: 44)
                .background(.white.opacity(0.12), in: Circle())
        }
        .buttonStyle(.plain)
        .disabled(sendingMemo)
        .help("Send a voice memo")
        .accessibilityLabel("Send a voice memo")
        .accessibilityIdentifier("voice.memo")
        .padding(.trailing, 20)
        .padding(.top, 16)
    }

    private func sendMemo(_ picked: URL) {
        sendingMemo = true
        memoError = nil
        Task {
            defer { sendingMemo = false }
            // Copy out of the picker's security scope first.
            let scoped = picked.startAccessingSecurityScopedResource()
            let copy = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString + "-" + picked.lastPathComponent)
            do {
                try FileManager.default.copyItem(at: picked, to: copy)
            } catch {
                if scoped { picked.stopAccessingSecurityScopedResource() }
                memoError = "Couldn't read the voice memo: \(error.localizedDescription)"
                return
            }
            if scoped { picked.stopAccessingSecurityScopedResource() }
            defer { try? FileManager.default.removeItem(at: copy) }
            do {
                _ = try await session.send(voiceMemo: copy)
            } catch is CancellationError {
            } catch {
                // Most errors also show in the voice view (session.error); a memo that was
                // silent or unreadable only throws, so say it here too.
                if session.error == nil { memoError = "Voice memo: \(error.localizedDescription)" }
            }
        }
    }
}

extension VoiceConnection {
    /// Voice mode through the Acorn server.
    static func acorn(api: APIClient, thread: String) -> VoiceConnection {
        VoiceConnection(
            join: {
                do {
                    let join = try await api.startVoice(thread: thread)
                    return Join(url: join.url, token: join.token)
                } catch let error as AcornError {
                    throw VoiceError.server(message: error.message, hint: error.hint)
                }
            },
            transcribe: { url in
                let data = try Data(contentsOf: url)
                do {
                    return try await api.transcribe(fileName: url.lastPathComponent, data: data)
                } catch let error as AcornError {
                    throw VoiceError.server(message: error.message, hint: error.hint)
                }
            })
    }
}
