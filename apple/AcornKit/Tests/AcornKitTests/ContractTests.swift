import Foundation
import Testing
@testable import AcornKit

/// What the server answers, read with the types of the app. The files in
/// Tests/Contract come from the real API: `go test ./internal/api -run
/// TestContract` in server/ checks that they are up to date, and `-update`
/// writes them anew. When a test here fails, the server and the app do not
/// agree: change the type, or put the field on a list below with a reason.
@Suite("Contract with the server")
struct ContractTests {
    /// Fields the server sends and the app does not use.
    static let unused: Set<String> = [
        // Times that nothing shows.
        "CalendarAccount.createdAt", "ChiefLesson.createdAt", "Connection.createdAt", "MailAccount.createdAt", "MailAccount.updatedAt", "PageCollection.createdAt",
        "PageCollection.updatedAt", "PageDataRow.createdAt", "Routine.createdAt", "Routine.updatedAt", "RoutineTrigger.createdAt",
        "WorkItem.createdAt", "WorkItem.updatedAt", "ApprovalRequest.decidedAt", "HelloEvent.serverTime", "TriggerState.groupUntil",
        "TriggerState.lastFiredAt", "WorkItem.closedAt",
        // Whose it is: the app asked for this bot, page or task, and knows.
        "AutoDecision.turnId", "BotMessageData.peerItemId", "ChiefLesson.botId", "PageDataChange.collectionId", "PageDataEvent.botId",
        "PageDeletedEvent.name", "Subagent.parent", "Told.botId", "Told.workId", "TurnEvent.inputItemId", "WorkItem.botId",
        "BotMessageData.replyToItemId", "MessageSource.channelId", "MessageSource.messageId", "TasksCardData.startedBy", "ToolCallData.toolCallId",
        // For the server and its bots, or needed only when a backup is put back.
        "ApprovalReview.ms", "BackupManifest.bytes", "BackupManifest.dataDir", "BackupManifest.format", "BackupManifest.keyId", "BackupManifest.kind",
        "BackupManifest.schemaVersion", "EventAccount.port", "EventAccount.user", "APIClient.KnownAddress.kind", "MailAccount.hint", "MeetingSpeaker.kind", "MeetingSpeaker.label",
        "Recovery.turns", "RuleEnds.from", "RuleSuggestion.choice", "RuleSuggestion.match", "SkillOrigin.hash", "TaskResultsData.source", "UserMessageData.prepared",
        "BackupOutcome.backupId", "BackupOutcome.safetyId", "EmailInfo.refreshTokenSecret", "MailOverview.channels", "ServerInfo.can", "ServerInfo.dataDir", "ServerInfo.setupComplete",
        // The app does not show these today. When it should, take them from this list.
        "ApprovalRequest.answers", "ApprovalRequest.edited", "AutoDecision.input", "BotMessageData.behind", "BotTask.report", "BotTask.resumes",
        "BotTask.timeoutMinutes", "BotTask.withChat", "Learned.over", "Memory.over", "MeetingCardData.joinAt", "MeetingCardData.notes", "MeetingSpeaker.named",
        "RoutineNoticeData.count", "RoutineRun.missed", "Told.actBy", "Told.reminder", "UserMessageData.call", "UserMessageData.others",
        "WorkItem.claim", "WorkItem.claimFrom", "WorkItem.claimState", "ApprovalRequest.noRule", "AutoDecision.noRule", "LimitWindow.windowMinutes",
        "PageDataChange.undoOf", "BotImport.Need.everyBot", "BotSpending.usesFallback", "OffsiteStatus.lastTryAt", "RemoteCalendar.shared",
        "SlackInfo.appTokenSecret", "SlackInfo.botTokenSecret",
    ]

    /// Events the server sends and the app does not use.
    static let unusedEvents: Set<String> = [
        "pong", // the answer to a "ping" message; the app uses the pings of the WebSocket itself
    ]

    /// Fields the app reads and no sample has.
    static let notInSamples: Set<String> = [
        "PageDataEvent.kept", // only in the answer to an undo
        "RoutineInput.schedule", // only in the bot templates of a server up to 0.3.0
        "UserMessageData.local", // the app's own, for a message that waits to be sent
        "UserMessageData.side", // only in a side question that was moved into the chat
    ]

    /// Groups of words the app has no type for.
    static let unusedWords: Set<String> = [
        // What the server and its tools say to each other.
        "Always", "Controls", "Deletes", "Hides", "Moves", "Person", "Reads", "Remembers", "RunsShell", "Sends", "Steers", "Works",
        "MailSendingNow", "ReportAll",
        // The app sends them, and never reads them.
        "OpAdd",
        // Fields on the list `unused`.
        "ClaimAsked", "ClaimedDone", "SpeakerPerson",
        // Read as plain text: the app shows it, or looks for some of the words and takes all others alike.
        "ChangeCreate", "ChangedByChat", "DecidedByReviewer", "EndHour", "PurposeBrain", "TurnByUser", "TurnRunning", "WorkByChat",
    ]

    static func file(_ name: String) throws -> [String: JSONValue] {
        let url = URL(filePath: #filePath).deletingLastPathComponent().deletingLastPathComponent().appending(path: "Contract/\(name).json")
        return try JSONDecoder().decode([String: JSONValue].self, from: Data(contentsOf: url))
    }

    @Test func answersAndEvents() throws {
        let report = StrictReport()
        var answers = try Self.file("answers")
        func check<T: Decodable>(_ route: String, _ type: T.Type) {
            guard let v = answers.removeValue(forKey: route) else { Issue.record("no sample of \(route)"); return }
            _ = report.read(type, v, from: route)
        }
        struct Told_: Decodable { var told: [Told] }
        struct Received: Decodable { var received: Int }
        struct Checks: Decodable { var checks: [ServerCheck] }
        struct Addresses: Decodable { var addresses: [APIClient.KnownAddress] }
        struct TextOnly: Decodable { var text: String }
        struct LogLevel: Decodable { var detailed: Bool }
        struct Moved: Decodable { var moved: [FileMove] }

        check("POST /api/pair", PairResponse.self)
        check("GET /api/info", ServerInfo.self)
        check("GET /api/devices", [Device].self)
        check("GET /api/device-settings", DeviceSettings.self)
        check("GET /api/features", FeatureStates.self)
        check("GET /api/bots", [Bot].self)
        check("GET /api/bots/{}", Bot.self)
        check("GET /api/bots/{}/internet", BotInternetState.self)
        check("GET /api/bots/{}/commands", [AgentCommand].self)
        check("GET /api/bots/{}/instructions/history", [InstructionVersion].self)
        check("GET /api/bots/{}/memories", [Memory].self)
        check("GET /api/bots/{}/memory-reach", MemoryReach.self)
        check("GET /api/bots/{}/side", SideEnvelope.self)
        check("GET /api/bot-templates", [BotTemplate].self)
        check("GET /api/groups", [BotGroup].self)
        check("GET /api/groups/{}", BotGroup.self)
        check("GET /api/chat-list", ChatList.self)
        check("GET /api/deleted", [DeletedThing].self)
        check("GET /api/threads/{}/items", ItemPage.self)
        check("GET /api/items/{}", Item.self)
        for route in answers.keys where route.hasPrefix("GET /api/items/{} ") { check(route, Item.self) }
        check("GET /api/search", SearchPage.self)
        check("GET /api/memories/recent", [Learned].self)
        check("GET /api/tasks", [BotTask].self)
        check("GET /api/tasks/{}", BotTask.self)
        check("GET /api/tasks/{} full", BotTask.self)
        check("GET /api/memories/recent full", [Learned].self)
        check("GET /api/search full", SearchPage.self)
        check("GET /api/meetings?q= full", MeetingHits.self)
        check("GET /api/pages/{}/data full", PageDataOverview.self)
        check("GET /api/decisions/{} full", AutoDecision.self)
        check("GET /api/routines", [Routine].self)
        check("GET /api/routines/week", RoutineWeek.self)
        check("GET /api/routines/{}/runs", [RoutineRun].self)
        check("GET /api/routines/{}/reports", [RoutineReport].self)
        check("GET /api/routines/{}/triggers/{}/key", WebhookSecrets.self)
        check("GET /api/event-sources", EventCatalog.self)
        check("GET /api/event-accounts/{}/options", EventOptions.self)
        check("GET /api/approvals", [ApprovalRequest].self)
        check("GET /api/approval-rules", [ApprovalRule].self)
        check("GET /api/rule-suggestions", [RuleSuggestion].self)
        check("GET /api/approval-settings", ApprovalSettings.self)
        check("GET /api/safety", SafetySettings.self)
        check("GET /api/decisions", AutoDecisionPage.self)
        check("GET /api/decisions/{}", AutoDecision.self)
        check("GET /api/secrets", [Secret].self)
        check("GET /api/connections", [Connection].self)
        check("GET /api/connection-catalog", [ConnectionTemplate].self)
        check("GET /api/channels", [Channel].self)
        check("GET /api/channels/{}", Channel.self)
        check("GET /api/channels/slack-manifest", SlackManifest.self)
        check("GET /api/agents", [AgentInfo].self)
        check("GET /api/agents/{}/models", [ModelInfo].self)
        check("GET /api/agent-settings", AgentSettings.self)
        check("GET /api/login-flows/{}", LoginFlow.self)
        check("GET /api/providers", [ProviderInfo].self)
        check("GET /api/providers/{}/models", [ModelInfo].self)
        check("GET /api/brains", BrainCatalog.self)
        check("GET /api/usage", UsageReport.self)
        check("GET /api/usage/limits", UsageLimitsPayload.self)
        check("GET /api/usage/spending", Spending.self)
        check("GET /api/usage/prices", PriceSettings.self)
        check("GET /api/pages", [Page].self)
        check("GET /api/pages/{}", Page.self)
        check("GET /api/pages/{}/versions", [PageVersion].self)
        check("GET /api/pages/{}/versions/{}", PageVersion.self)
        check("GET /api/pages/{}/data", PageDataOverview.self)
        check("GET /api/pages/{}/data/{}", PageCollectionContent.self)
        check("GET /api/pages/{}/data/{}/changes", [PageDataChange].self)
        check("GET /api/files", [FileEntry].self)
        check("GET /api/files/search", FileSearchPage.self)
        check("GET /api/files/search all", FileMatches.self)
        check("POST /api/files/move", Moved.self)
        check("POST /api/files/folder", FileEntry.self)
        check("GET /api/memories/search", FoundMemories.self)
        check("GET /api/skills", [Skill].self)
        check("GET /api/skills/{}", Skill.self)
        check("GET /api/skills/{} imported", Skill.self)
        check("GET /api/notifications", [AcornNotification].self)
        check("GET /api/voice", VoiceInfo.self)
        check("GET /api/voice/voices", [VoiceOption].self)
        check("GET /api/voice/server", VoiceServerModels.self)
        check("POST /api/voice/print", VoicePrint.self)
        check("POST /api/voice/test", VoiceTrial.self)
        check("GET /api/voice/terms", [VoiceTerm].self)
        check("GET /api/link-previews", LinkPreview.self)
        check("GET /api/link-previews/settings", LinkPreview.Settings.self)
        check("GET /api/turn-settings", TurnSettings.self)
        check("GET /api/backups", BackupOverview.self)
        check("GET /api/backups/offsite/files", [OffsiteCopy].self)
        check("GET /api/bot-limits", BotLimitsState.self)
        check("GET /api/doctor", Checks.self)
        check("GET /api/update", ServerUpdate.self)
        check("GET /api/addresses", Addresses.self)
        check("GET /api/diagnostics", TextOnly.self)
        check("GET /api/log", LogLevel.self)
        check("GET /api/ntfy", NtfySettings.self)
        check("GET /api/skills/{}/file", SkillFileText.self)
        check("GET /api/skill-imports/{}/file", SkillFileText.self)
        check("POST /api/skill-imports", SkillImport.self)
        check("GET /api/bots/{}/share", BotShare.self)
        check("GET /api/bot-imports/{}/page", TextOnly.self)
        check("POST /api/bot-imports", BotImport.self)
        check("POST /api/memory-imports", MemoryImportList.self)
        check("GET /api/calendars", CalendarOverview.self)
        check("GET /api/storage", ServerStorage.self)
        check("GET /api/meetings", MeetingPage.self)
        check("GET /api/meetings?q=", MeetingHits.self)
        check("GET /api/meetings/{}", Meeting.self)
        check("GET /api/meetings/{}/transcript", MeetingSegments.self)
        check("GET /api/meetings/{}/audio/{}", Received.self)
        check("GET /api/meetings/setup", MeetingSetup.self)
        check("GET /api/meetings/upcoming", UpcomingMeetings.self)
        check("GET /api/chief/{}", ChiefOfStaff.self)
        check("GET /api/chief/{}/work", WorkLists.self)
        check("GET /api/chief/{}/told", Told_.self)
        check("GET /api/mail", MailOverview.self)
        check("GET /api/apple", AppleOverview.self)
        #expect(answers.isEmpty, "samples that nothing here reads: \(answers.keys.sorted())")

        for (type, v) in try Self.file("events") where !Self.unusedEvents.contains(type) {
            guard let e = report.read(EventEnvelope.self, v, from: "event \(type)") else { continue }
            if case .unknown = e.event { report.problems.append("event \(type): the app does not know it") }
        }

        let ignored = report.ignored.subtracting(["EventEnvelope.data"])
        let unasked = report.asked.subtracting(report.found)
        func say(_ title: String, _ list: some Collection<String>) {
            #expect(list.isEmpty, "\(title):\n\(Set(list).sorted().joined(separator: "\n"))")
        }
        say("The app cannot read this", report.problems)
        say("The server sends this and the app does not read it (list `unused`)", ignored.subtracting(Self.unused))
        say("The app reads this and no answer has it (list `notInSamples`)", unasked.subtracting(Self.notInSamples))
        say("On the list `unused` for nothing", Self.unused.subtracting(ignored))
        say("On the list `notInSamples` for nothing", Self.notInSamples.subtracting(unasked))
    }

    /// Every word the server has for a kind or a state is one the app knows.
    /// (An unknown one turns into a default, so nothing else would show it.)
    @Test func words() throws {
        let words = try Self.file("words")
        var left = Set(words.keys)
        func check<E: OpenEnum>(_ group: String, _ type: E.Type, except: Set<String> = []) {
            guard case .array(let list)? = words[group] else { Issue.record("the server has no group \(group)"); return }
            left.remove(group)
            for case .string(let w) in list where !except.contains(w) {
                #expect(E(rawValue: w) != nil, "\(E.self) does not know \"\(w)\" (\(group))")
            }
        }
        check("ActionRunning", PageRunState.self)
        check("DecisionAllowOnce", ApprovalOptionKind.self)
        check("ApprovalPending", ApprovalState.self)
        check("RiskLow", Risk.self)
        check("ActionAllow", RuleAction.self)
        check("AuthorUser", AuthorType.self)
        check("BecauseRule", ApprovalBecause.Kind.self)
        check("ByRule", AutoDecider.self)
        check("CauseSignedOut", RecoveryCause.self)
        check("ColText", PageColumnType.self)
        check("DeletedBot", DeletedKind.self)
        check("DoingReading", BotDoing.self)
        check("EndedDate", RoutineEnd.self)
        check("FallbackDefault", FallbackMode.self)
        check("FeedbackNotUseful", ToldFeedback.self, except: ["note"]) // the kind of a lesson
        check("HandoffNative", HandoffMode.self)
        check("ItemQueued", ItemStatus.self)
        check("KindUserMessage", ItemKind.self)
        check("LoginStarting", LoginState.self)
        check("MailAuthPassword", MailAuth.self)
        check("MailTLS", MailSecurity.self, except: ["none"]) // only for a mail server on the same machine, and never set by the app
        check("MeetingBot", MeetingSource.self)
        check("MeetingScheduled", MeetingState.self)
        check("MemoryCore", MemoryKind.self)
        check("SourceBot", MemorySource.self)
        check("MentionBot", MentionKind.self)
        check("MissedRunOnce", MissedPolicy.self)
        check("NoticeMissed", RoutineNoticeEvent.self)
        check("NotifyAlways", RoutineNotify.self)
        check("PageMarkdown", PageFormat.self)
        check("PlatformMacOS", DevicePlatform.self)
        check("PlatformMeet", MeetingPlatform.self)
        check("PresetAutonomous", ApprovalPreset.self)
        check("RecoveryOpen", RecoveryState.self)
        check("ReviewAllow", ReviewDecision.self)
        check("ReviewOff", ReviewMode.self)
        check("RunRunning", RunStatus.self)
        check("ScheduleCron", ScheduleType.self)
        check("SignInWaiting", SignInState.self)
        check("StateIdle", BotState.self)
        check("SuggestionOpen", SuggestionState.self)
        check("TaskQueued", TaskState.self)
        check("TaskAgent", TaskKind.self)
        check("ToldSent", ToldState.self)
        check("TranscriptScribe", MeetingTranscript.Source.self)
        check("TriggerSchedule", TriggerType.self, except: ["manual"]) // of a run, not of a trigger
        check("TriggerSchedule", RunTrigger.self)
        check("WarnIrreversible", ApprovalWarning.Kind.self)
        check("WatchURL", WatchKind.self)
        check("WorkOfUser", OpenWorkOwner.self)
        check("WorkOpen", OpenWorkState.self)
        check("RightsAll", DeviceRights.self)
        check("InternetAll", InternetAccess.self)
        check("MailSendingUnknown", MailSending.self)
        check("ProviderAnthropic", ProviderKind.self)
        check("SourceTelegram", ChannelKind.self)
        check("OpIs", EventFilterOp.self)
        check("CreatedByUser", CreatedBy.self)
        // One group of the server for the states of two things.
        check("PartNone", MeetingTranscript.State.self, except: ["writing", "ready"])
        check("PartNone", MeetingNotes.State.self, except: ["live", "working", "final"])
        #expect(left == Self.unusedWords, "Compare a new group above, or put it on the list `unusedWords` with a reason")
    }
}
