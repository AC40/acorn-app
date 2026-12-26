import SwiftUI

public enum AppearanceMode: String, CaseIterable, Identifiable, Sendable {
    case system, light, dark
    public var id: String { rawValue }
    public var colorScheme: ColorScheme? { self == .light ? .light : self == .dark ? .dark : nil }
}

/// Settings › Appearance, on the Mac and on the iPhone.
struct AppearanceSettings: View {
    @AppStorage("appearance") private var appearance: AppearanceMode = .system
    @AppStorage(AcornTheme.key) private var theme: AcornTheme = .acorn
    @AppStorage(ThreadDisplay.key) private var display = ThreadDisplay()
    @AppStorage(BusyDelivery.storageKey) private var busyEnter: BusyDelivery = .queue
    @AppStorage(SuggestedMessage.key) private var suggests = true
    #if os(macOS)
    @AppStorage(ThreadWidth.key) private var threadWidth: ThreadWidth = .normal
    @AppStorage(SendKey.storageKey) private var sendKey: SendKey = .return
    #else
    @Environment(\.colorScheme) private var scheme
    #endif

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            SettingsGroup(String(localized: "Theme")) {
                themes
                RowDivider()
                ChoiceRow(String(localized: "Light or dark"), subtitle: String(localized: "System follows your device."), selection: $appearance, options: AppearanceMode.allCases, id: "settings.appearance") { $0.title }
            }
            SettingsGroup(String(localized: "App icon"), footer: AppIconPicker.note) { AppIconPicker().padding(14) }
            #if os(macOS)
            SettingsGroup(String(localized: "Text")) { TextSizeRow() }
            #endif
            SettingsGroup(String(localized: "Thread")) {
                #if os(macOS)
                ChoiceRow(String(localized: "Width"), subtitle: String(localized: "How wide the text of a chat may become in a large window."), selection: $threadWidth, options: ThreadWidth.allCases, id: "settings.thread.width") { $0.title }
                RowDivider()
                #endif
                SettingsRow(title: String(localized: "Link previews"), subtitle: LinkPreviewSwitch.note) { LinkPreviewSwitch() }
                RowDivider()
                ChoiceRow(String(localized: "Tool calls"), subtitle: toolCallsNote, selection: $display.toolCalls, options: ThreadDisplay.ToolCalls.allCases, id: "settings.thread.toolCalls") { $0.title }
                RowDivider()
                SettingsRow(title: String(localized: "Thinking"), subtitle: String(localized: "The bot's reasoning before it answers, folded to one line.")) {
                    Toggle("Thinking", isOn: $display.showsThinking).labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                }
                RowDivider()
                summary
            }
            SettingsGroup(String(localized: "Message field")) {
                #if os(macOS)
                ChoiceRow(String(localized: "Send with"), subtitle: sendKey.note, selection: $sendKey, options: SendKey.allCases, id: "settings.sendKey") { $0.title }
                RowDivider()
                #endif
                ChoiceRow(String(localized: "While a bot works, Send…"), subtitle: busyEnterNote, selection: $busyEnter, options: BusyDelivery.allCases, id: "settings.busyEnter") { $0.title }
                RowDivider()
                SettingsRow(title: String(localized: "Suggest the next message"), subtitle: suggestNote) {
                    Toggle("Suggest the next message", isOn: $suggests).labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                        .accessibilityIdentifier("settings.suggest")
                }
            }
        }
    }

    // MARK: Theme

    private var themes: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .top, spacing: 12) {
                ForEach(AcornTheme.allCases) { option in
                    Button { theme = option } label: {
                        VStack(alignment: .leading, spacing: 6) {
                            swatch(option)
                                .acornOutline(radius: Radius.m, stroke: theme == option ? AcornColor.accent : AcornColor.hairline, lineWidth: theme == option ? 2 : 1)
                            Text(option.title).font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink)
                            #if os(macOS)
                            note(option)
                            #endif
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("settings.theme.\(option.rawValue)")
                    .accessibilityAddTraits(theme == option ? .isSelected : [])
                }
            }
            #if os(iOS)
            // A third of the phone is too narrow for a sentence.
            note(theme)
            #endif
        }
        .padding(14)
    }

    private func note(_ option: AcornTheme) -> some View {
        Text(option.note).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
    }

    @ViewBuilder private func swatch(_ option: AcornTheme) -> some View {
        #if os(macOS)
        ThemeSwatch(theme: option, mode: appearance).frame(height: 84)
        #else
        // The sketch of one window, drawn at its own size and scaled to the column.
        GeometryReader { g in
            ThemeSwatch(theme: option, mode: scheme == .dark ? .dark : .light)
                .frame(width: 106, height: 76)
                .scaleEffect(g.size.width / 106, anchor: .topLeading)
        }
        .aspectRatio(106 / 76, contentMode: .fit)
        #endif
    }

    // MARK: Thread

    private var toolCallsNote: String {
        switch display.toolCalls {
        case .steps: String(localized: "A card with a row for each step.")
        case .line where PlatformTouch.isTouch: String(localized: "One line, such as “Used 3 tools”. Tap it to see the steps.")
        case .line: String(localized: "One line, such as “Used 3 tools”. Click it to see the steps.")
        case .hidden: String(localized: "Not shown. Approvals and errors still appear.")
        }
    }

    private static let sampleTurn = TurnSummaryData(durationMs: 13_000, toolCalls: 3, brain: .acp("claude-acp"), usage: TokenUsage(inputTokens: 500, outputTokens: 155))

    private var summary: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text("Line after each answer").font(.acornBody).foregroundStyle(AcornColor.ink)
            FlowLayout(spacing: 6) {
                summaryChip(String(localized: "Time"), $display.summaryTime)
                summaryChip(String(localized: "Tool count"), $display.summaryTools)
                summaryChip(String(localized: "Model"), $display.summaryModel)
                summaryChip(String(localized: "Tokens"), $display.summaryTokens)
            }
            let sample = TurnSummaryView.parts(Self.sampleTurn, display: display) { _ in "Sonnet 5.5" }
            HStack(spacing: 6) {
                if sample.isEmpty {
                    Text("No line is shown.")
                } else {
                    Image(systemName: "checkmark").font(.system(size: 8, weight: .heavy))
                    Text(sample.joined(separator: " · "))
                }
            }
            .font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
            .accessibilityIdentifier("settings.thread.summarySample")
        }
        .groupRow(vertical: 12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .settingsMark(String(localized: "Line after each answer"))
    }

    private func summaryChip(_ title: String, _ isOn: Binding<Bool>) -> some View {
        Button { isOn.wrappedValue.toggle() } label: {
            Chip(title, icon: isOn.wrappedValue ? "checkmark" : nil, isOn: isOn.wrappedValue).fixedSize()
                #if os(iOS)
                .frame(minHeight: 44)
                .contentShape(Rectangle())
                #endif
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(isOn.wrappedValue ? .isSelected : [])
    }

    // MARK: Message field

    private var busyEnterNote: String {
        #if os(macOS)
        let others = String(localized: "\(sendKey.alternateKeys) does the other. Only on this Mac.")
        #else
        let others = String(localized: "Hold the send button for the others. Only on this \(AuthKind.device).")
        #endif
        return "\(BusyDelivery.note(busyEnter)) \(others)"
    }

    private var suggestNote: String {
        PlatformTouch.isTouch ? String(localized: "After an answer, in gray in the empty message field. “Use” takes it. It comes from a small, cheap model.")
            : String(localized: "After an answer, in gray in the empty field. ⇥ takes it. Uses a small, cheap model.")
    }
}

/// A small sketch of a window in a theme: page, card, text and accent.
struct ThemeSwatch: View {
    var theme: AcornTheme
    var mode: AppearanceMode
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        HStack(spacing: 0) {
            switch mode {
            case .system:
                half(dark: false)
                half(dark: true)
            case .light: half(dark: false)
            case .dark: half(dark: true)
            }
        }
        .clipShape(RoundedRectangle(cornerRadius: Radius.m, style: .continuous))
        .accessibilityHidden(true)
    }

    /// Flexible in width: three cards side by side fit a 720 point window
    /// also when each shows a light and a dark half.
    private func half(dark: Bool) -> some View {
        let p = theme.sample(dark: dark)
        return VStack(alignment: .leading, spacing: 7) {
            RoundedRectangle(cornerRadius: 2.5).fill(p.ink).frame(maxWidth: 38).frame(height: 5)
            RoundedRectangle(cornerRadius: Radius.s, style: .continuous).fill(p.card)
                .overlay(RoundedRectangle(cornerRadius: Radius.s, style: .continuous).strokeBorder(p.ink.opacity(0.12), lineWidth: 1))
                .overlay(alignment: .leading) {
                    VStack(alignment: .leading, spacing: 4) {
                        Capsule().fill(p.ink.opacity(0.45)).frame(maxWidth: 46).frame(height: 3.5)
                        Capsule().fill(p.ink.opacity(0.25)).frame(maxWidth: 30).frame(height: 3.5)
                    }
                    .padding(.horizontal, 8)
                }
                .frame(maxWidth: 84).frame(height: textScaled(30))
            Capsule().fill(p.accent).frame(maxWidth: 34).frame(height: 10)
        }
        .padding(11)
        .frame(minWidth: 0, maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(LinearGradient(colors: p.page, startPoint: .topLeading, endPoint: .bottomTrailing))
        .clipped()
    }
}
