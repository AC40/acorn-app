#if os(macOS)
import AcornKit
import SwiftUI

struct LiveCallSlot: View {
    @Environment(AppModel.self) private var app

    var body: some View {
        let calls = app.root.calls
        VStack(spacing: 0) {
            if let call = calls.current {
                LiveCallRow(bot: app.store?.bot(call.bot.id) ?? call.bot, isMuted: call.isMuted, hasStopped: call.hasStopped,
                            show: calls.show, toggleMute: calls.toggleMute, hangUp: calls.end)
                    .padding(.horizontal, 10).padding(.top, 4)
                    .transition(.reveal)
            }
        }
        .animation(Motion.standard, value: calls.current?.id)
    }
}

struct LiveCallRow: View {
    var bot: Bot
    var isMuted: Bool
    var hasStopped: Bool
    var show: () -> Void
    var toggleMute: () -> Void
    var hangUp: () -> Void

    private var tint: Color { hasStopped ? AcornColor.rust : isMuted ? AcornColor.amber : AcornColor.moss }
    private var state: String {
        hasStopped ? String(localized: "Call stopped") : isMuted ? String(localized: "On a call, muted") : String(localized: "On a call")
    }

    var body: some View {
        HStack(spacing: 2) {
            Button(action: show) {
                HStack(spacing: Space.s) {
                    BotAvatar(bot: bot, size: textScaled(24))
                    VStack(alignment: .leading, spacing: 0) {
                        Text(bot.name).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(1)
                        Text(state).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
                    }
                    Spacer(minLength: 0)
                }
                .padding(.leading, 8).padding(.vertical, 5)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help(AppAction.voice.hint(String(localized: "Show Call")))
            .accessibilityLabel("Call with \(bot.name)")
            .accessibilityValue(state)
            .accessibilityHint("Shows the call window")
            .accessibilityIdentifier("call.show")
            if !hasStopped {
                Button(action: toggleMute) { Image(systemName: isMuted ? "mic.slash.fill" : "mic.fill").contentTransition(.symbolSwap) }
                    .buttonStyle(.acornIcon(size: 24))
                    .help(isMuted ? "Unmute" : "Mute")
                    .accessibilityLabel(isMuted ? "Unmute" : "Mute")
                    .accessibilityIdentifier("call.mute")
            }
            Button(action: hangUp) { Image(systemName: hasStopped ? "xmark" : "phone.down.fill").foregroundStyle(AcornColor.rust) }
                .buttonStyle(.acornIcon(size: 24))
                .help(hasStopped ? "Close" : "End Call")
                .accessibilityLabel(hasStopped ? "Close" : "End Call")
                .accessibilityIdentifier("call.end")
                .padding(.trailing, 4)
        }
        .acornSurface(tint.opacity(0.10), radius: Radius.s, stroke: tint.opacity(0.28))
        .accessibilityElement(children: .contain)
    }
}
#endif
