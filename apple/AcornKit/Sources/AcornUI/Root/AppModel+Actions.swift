import SwiftUI

extension AppModel {
    /// A short note at the bottom of the window: what a key press just did.
    public struct Notice: Equatable, Sendable {
        public var text: String
        public var symbol: String
        public var stamp = Date()
    }

    /// True when the action can run now. The menus and the palette use it.
    public func canPerform(_ action: AppAction) -> Bool {
        // Also without a server: the first setup is where people get stuck.
        if action == .feedback { return !isLocked }
        if action == .whatsNew { return !isLocked && ReleaseNotes.current != nil }
        guard let store, !isOnboarding, !isLocked, !action.isApprovalKey, action.worksHere else { return false }
        if let parent, !action.staysInChatWindow { return parent.canPerform(action) }
        if action.needsEverything, !store.maySetUp { return false }
        // What runs already can still be stopped.
        if let f = action.feature, !store.has(f), !(action == .recordCall && recordings.isRecording) { return false }
        // ⌘F on the Files page finds files, in a meeting its words.
        if action == .find, selection == .library(.files) || selection?.isMeeting == true { return true }
        switch action.scope {
        case .anywhere: break
        case .chat: if currentChat == nil { return false }
        case .bot: if selectedBot == nil { return false }
        }
        switch action {
        case .back, .forward: return canGo(back: action == .back)
        case .openWindow: return windowChat == nil && !isDemo
        case .lock: return root.system?.lock.settings.isOn == true
        case .recordCall: return recordings.isRecording || recordings.recorder != nil
        case .newGroup: return store.bots.count >= BotGroup.minMembers
        case .quickMessage: return !store.bots.isEmpty
        case .stop: return selectedBot?.status.state.isBusy == true || selectedGroup?.status.state.isBusy == true
        case .editQueued, .sendQueuedNow: return firstQueued != nil
        case .steerQueued: return selectedBot?.status.canSteer == true && firstQueued != nil
        case .moreEffort: return brain(steppedBy: 1) != nil
        case .lessEffort: return brain(steppedBy: -1) != nil
        default: return true
        }
    }

    /// Runs an action. False when it cannot run now, so that the key goes on
    /// to whatever else wants it.
    @discardableResult
    public func perform(_ action: AppAction) -> Bool {
        guard canPerform(action) else { return false }
        if let parent, !action.staysInChatWindow {
            parent.showMainWindow?()
            return parent.perform(action)
        }
        switch action {
        case .palette:
            paletteMessagesOnly = false
            showsCommandPalette.toggle()
        case .searchMessages:
            paletteMessagesOnly = true
            showsCommandPalette = true
        case .find where selection == .library(.files): filesSearchToken += 1
        case .find where selection?.isMeeting == true: meetingFindToken += 1
        case .find: findToken += 1
        case .findNext: findNextToken += 1
        case .findPrevious: findPreviousToken += 1
        case .previousQuestion, .nextQuestion:
            questionStep = action == .previousQuestion ? -1 : 1
            questionToken += 1
        case .reply: replyToken += 1
        case .editQueued: editQueuedToken += 1
        case .steerQueued: steerFirstQueued()
        case .sendQueuedNow: sendFirstQueuedNow()
        case .inbox: selection = .inbox
        case .routines, .meetings, .tasks, .files, .pages, .skills, .usage: selection = action.page.map(SidebarItem.library)
        case .joinCall: meetingSheet = .sendBot("")
        case .recordCall: if recordings.isRecording { recordings.stop() } else { meetingSheet = .record }
        case .settings:
            guard let openSettingsWindow else { return false }
            openSettingsWindow()
        case .addMail: addMailAccount()
        case .connections: openSettings(.init(.connections))
        case .secrets: openSettings(.init(.secrets))
        case .nextBot, .previousBot: return openNeighbour(by: action == .nextBot ? 1 : -1)
        case .nextUnread: openNextNeedy()
        case .back, .forward: return go(back: action == .back)
        case .pinChat, .markUnread, .muteChat, .hideChat, .renameChat, .duplicateBot, .shareBot, .exportChat, .openWindow, .freshSession, .botSettings:
            return currentChat.map { perform(action, on: $0) } ?? false
        case .unreadOnly: withAnimation(Motion.standard) { chatPrefs.unreadOnly.toggle() }
        case .newBot: showsNewBot = true
        case .newGroup: showsNewGroup = true
        case .importBot: importingBot = BotFilePick()
        case .quickMessage:
            #if os(macOS)
            QuickMessageCenter.shared.open(root)
            #endif
        case .focusMessage: composerFocusToken += 1
        case .attach: composerAttachToken += 1
        case .captureWindow, .captureArea:
            #if os(macOS)
            composerCaptureKind = action == .captureWindow ? .window : .area
            composerCaptureToken += 1
            #endif
        case .voice: composerVoiceToken += 1
        case .dictate: composerDictateToken += 1
        case .readAloud: return readLastAnswer()
        case .brain: showsBrainPickerFor = selectedBot?.id
        case .sideQuestion: toggleSideQuestion()
        case .compact: if let bot = selectedBot { compactSession(bot) }
        case .moreEffort: stepEffort(by: 1)
        case .lessEffort: stepEffort(by: -1)
        case .copyAnswer: copyLastAnswer()
        case .memory: botSettings = selectedBot.map { .init(botId: $0.id, section: .memory) }
        case .openWork: botSettings = selectedBot.map { .init(botId: $0.id, section: .chief) }
        case .approve, .allowAlways, .deny, .denyWithNote: return false
        case .sidebar: sidebarToggleToken += 1
        case .stop:
            guard let thread = openThread else { return false }
            store?.attempt { _ in try await thread.cancelTurn() }
        case .details: return toggleDetails()
        case .toolCalls: nextToolCallStyle()
        case .theme: nextTheme()
        case .lock: root.system?.lock.lockNow()
        case .textLarger: return changeTextSize(by: 1)
        case .textSmaller: return changeTextSize(by: -1)
        case .textNormal: return changeTextSize(by: 0)
        case .reconnect:
            store?.reconnectNow()
            notice = Notice(text: String(localized: "Reconnecting"), symbol: action.symbol)
        case .feedback: askForFeedback()
        case .whatsNew:
            root.showMainWindow?()
            root.showsWhatsNew = true
        case .shortcuts: showsShortcuts = true
        }
        return true
    }

    // MARK: What the actions do

    /// The thread of the open chat.
    private var openThread: ThreadStore? { currentChat.flatMap { store?.thread(for: $0) } }

    private var firstQueued: Item? { openThread?.queued.first }

    private func steerFirstQueued() {
        guard let thread = openThread, let first = firstQueued else { return }
        store?.attempt { [weak self] _ in
            if try await thread.steerQueued(first.id) == false {
                self?.notice = Notice(text: String(localized: "The turn had ended. It runs next"), symbol: "text.append")
            }
        }
    }

    private func sendFirstQueuedNow() {
        guard let thread = openThread, let first = firstQueued else { return }
        store?.attempt { _ in try await thread.sendQueuedNow(first.id) }
    }

    /// Bots and groups, in the sidebar's order.
    private func openNeighbour(by delta: Int) -> Bool {
        guard let next = Self.neighbour(of: currentChat?.id, in: visibleChats.map(\.id), by: delta) else { return false }
        open(chat: next)
        return true
    }

    /// The next chat with something for the reader, else the Inbox.
    /// Folded sections count; hidden chats do not.
    private func openNextNeedy() {
        guard let store else { return }
        let order = chatLayout.parts.filter { $0.kind != .hidden }.flatMap(\.entries)
        let waiting = store.chatsWithApprovals
        let needy = order.filter { $0.unreadCount > 0 || waiting.contains($0.id) }.map(\.id)
        if let next = Self.nextNeedy(after: currentChat?.id, order: order.map(\.id), needy: needy) {
            open(chat: next)
        } else if store.inboxCount > 0 {
            selection = .inbox
        } else {
            notice = Notice(text: String(localized: "No bot needs you"), symbol: "checkmark.circle")
        }
    }

    private func toggleSideQuestion() {
        guard let bot = selectedBot else { return }
        if panel == .side(bot.id) { panel = nil } else { askSide(bot) }
    }

    /// The brain of the open bot one effort level up or down; nil at the end of the scale.
    private func brain(steppedBy delta: Int) -> Brain? {
        guard let store, let bot = selectedBot else { return nil }
        return BrainLevel.stepped(bot.brain, models: store.models(for: bot.brain), by: delta)
    }

    private func stepEffort(by delta: Int) {
        guard let store, let bot = selectedBot, let next = brain(steppedBy: delta) else { return }
        if let level = BrainLevel(brain: next, models: store.models(for: next)), let i = level.index {
            notice = Notice(text: "\(level.option.name): \(ModelOption.label(level.values[i]))", symbol: (delta > 0 ? AppAction.moreEffort : .lessEffort).symbol)
        }
        store.attempt { _ = try await $0.switchBrain(botId: bot.id, to: next) }
    }

    private func copyLastAnswer() {
        guard let text = openThread?.items.last(where: { $0.kind == .assistantMessage && !($0.text ?? "").isEmpty })?.text else {
            notice = Notice(text: String(localized: "No answer to copy yet"), symbol: "doc.on.doc")
            return
        }
        Clipboard.copy(text)
        notice = Notice(text: String(localized: "Copied the last answer"), symbol: "doc.on.doc.fill")
    }

    /// Shows or hides the details beside the chat. Without room for them
    /// their page opens, on the Mac the settings of the chat.
    private func toggleDetails() -> Bool {
        #if os(iOS)
        if hasPanel { Motion.toggle(opening: !showsSidePanel) { showsSidePanel.toggle() } } else { infoToken += 1 }
        #else
        // The system animates its own column.
        guard hasPanel else { return perform(.botSettings) }
        showsSidePanel.toggle()
        #endif
        return true
    }

    private func nextToolCallStyle() {
        let defaults = UserDefaults.standard
        var display = ThreadDisplay(rawValue: defaults.string(forKey: ThreadDisplay.key) ?? "") ?? ThreadDisplay()
        let all = ThreadDisplay.ToolCalls.allCases
        display.toolCalls = all[((all.firstIndex(of: display.toolCalls) ?? 0) + 1) % all.count]
        defaults.set(display.rawValue, forKey: ThreadDisplay.key)
        notice = Notice(text: String(localized: "Tool calls: \(display.toolCalls.title)"), symbol: AppAction.toolCalls.symbol)
    }

    private func nextTheme() {
        let all = AcornTheme.allCases
        let next = all[((all.firstIndex(of: AcornTheme.stored) ?? 0) + 1) % all.count]
        UserDefaults.standard.set(next.rawValue, forKey: AcornTheme.key)
        notice = Notice(text: String(localized: "Theme: \(next.title)"), symbol: AppAction.theme.symbol)
    }

    private func askForFeedback() {
        #if os(macOS)
        if store != nil, !isOnboarding, !root.showsFeedback {
            Task {
                // The command palette is gone from the window by then.
                try? await Task.sleep(for: .milliseconds(60))
                root.feedbackWindow = WindowPicture.take()
                root.showMainWindow?()
                root.showsFeedback = true
            }
            return
        }
        #endif
        root.showMainWindow?()
        root.showsFeedback = true
    }

    /// The bot before or after one in the list; the list goes round. With no
    /// bot open: the first one down, the last one up.
    nonisolated static func neighbour(of id: String?, in ids: [String], by delta: Int) -> String? {
        guard !ids.isEmpty else { return nil }
        guard let id, let i = ids.firstIndex(of: id) else { return delta > 0 ? ids.first : ids.last }
        guard ids.count > 1 else { return nil }
        return ids[(i + delta + ids.count) % ids.count]
    }

    /// The next bot with something for the reader, looking down the list from
    /// the open bot and round to the top. Not the open bot itself.
    nonisolated static func nextNeedy(after id: String?, order: [String], needy: [String]) -> String? {
        let start = id.flatMap { order.firstIndex(of: $0) }.map { $0 + 1 } ?? 0
        let rotated = Array(order[min(start, order.count)...] + order[..<min(start, order.count)])
        return rotated.first { needy.contains($0) && $0 != id }
    }
}

extension AppModel {
    /// Does something to one chat, open or not: from its menu, or to the open
    /// one from a key. False for an action that is not about a chat.
    @discardableResult
    func perform(_ action: AppAction, on chat: ChatEntry) -> Bool {
        guard let store else { return false }
        let facts = ChatFacts(chat, in: store)
        switch action {
        case .pinChat: setPinned(chat.id, !facts.isPinned)
        case .markUnread: if facts.isUnread { markRead(chat) } else { markUnread(chat) }
        case .muteChat: setMuted(chat.id, !facts.isMuted)
        case .hideChat: setHidden(chat.id, !facts.isHidden)
        case .renameChat: renamingChat = chat.id
        case .openWindow: openChatWindow?(chat.id)
        case .botSettings:
            switch chat {
            case .bot(let b): botSettings = .init(botId: b.id)
            case .group(let g): editGroup = .init(groupId: g.id)
            }
        case .duplicateBot:
            guard case .bot(let b) = chat else { return false }
            duplicatingBot = BotRef(id: b.id)
        case .shareBot:
            guard case .bot(let b) = chat else { return false }
            sharingBot = BotRef(id: b.id)
        case .exportChat: exportingChat = chat
        case .freshSession:
            guard case .bot(let b) = chat else { return false }
            freshSession(b)
        default: return false
        }
        return true
    }
}
