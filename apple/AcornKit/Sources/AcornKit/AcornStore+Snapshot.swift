import Foundation
import Observation

extension AcornStore {

    // MARK: Snapshot (offline cache, previews, tests)

    public struct Snapshot: Codable, Sendable {
        public var serverInfo: ServerInfo?
        public var bots: [Bot]
        public var approvals: [ApprovalRequest]
        public var notifications: [AcornNotification]
        public var routines: [Routine]
        public var brains: BrainCatalog
        public var groups: [BotGroup]
        public var chatList: ChatList
        public init(serverInfo: ServerInfo? = nil, bots: [Bot] = [], approvals: [ApprovalRequest] = [], notifications: [AcornNotification] = [],
                    routines: [Routine] = [], brains: BrainCatalog = BrainCatalog(), groups: [BotGroup] = [],
                    chatList: ChatList = ChatList()) {
            self.chatList = chatList
            self.groups = groups
            self.serverInfo = serverInfo
            self.bots = bots
            self.approvals = approvals
            self.notifications = notifications
            self.routines = routines
            self.brains = brains
        }
    }

    /// Writes the newest page of every loaded thread to the thread cache.
    public func saveThreadCaches() {
        for t in threads.values { t.saveCache() }
        meetings.saveNow()
    }

    public var snapshot: Snapshot {
        Snapshot(serverInfo: serverInfo, bots: bots, approvals: approvals, notifications: notifications, routines: routines, brains: brains, groups: groups,
                 chatList: chatList)
    }

    /// Shows cached state at once while the live data loads.
    public func restore(_ s: Snapshot) {
        serverInfo = s.serverInfo
        take(bots: s.bots)
        groups = s.groups.sorted { $0.sortDate > $1.sortDate }
        approvals = s.approvals
        notifications = s.notifications
        routines = s.routines
        brains = s.brains
        chatList = s.chatList
        hasLoaded = true
    }
}
