#if os(macOS)
import Darwin
import Foundation

/// Runs a program in its own process group with a timeout and capped output.
/// Cancelling the calling task, or the timeout, kills the whole group (the shell and
/// everything it started): SIGTERM first, SIGKILL two seconds later.
enum ProcessRunner {
    struct Result: Sendable {
        var exitCode: Int32
        var stdout: Data
        var stderr: Data
        var timedOut: Bool
        var stdoutTruncated: Bool
        var stderrTruncated: Bool
        var cancelled: Bool
    }

    static func run(executable: String, arguments: [String], stdin: Data? = nil,
                    workingDirectory: String? = nil, environment: [String: String]? = nil,
                    timeout: TimeInterval, outputLimit: Int) async throws -> Result {
        var outPipe: [Int32] = [0, 0]
        var errPipe: [Int32] = [0, 0]
        var inPipe: [Int32] = [0, 0]
        guard pipe(&outPipe) == 0, pipe(&errPipe) == 0, pipe(&inPipe) == 0 else {
            throw ComputerError(.failed, "Could not create pipes (\(String(cString: strerror(errno)))).")
        }

        var actions: posix_spawn_file_actions_t?
        posix_spawn_file_actions_init(&actions)
        defer { posix_spawn_file_actions_destroy(&actions) }
        posix_spawn_file_actions_adddup2(&actions, inPipe[0], 0)
        posix_spawn_file_actions_adddup2(&actions, outPipe[1], 1)
        posix_spawn_file_actions_adddup2(&actions, errPipe[1], 2)
        for fd in [inPipe[0], inPipe[1], outPipe[0], outPipe[1], errPipe[0], errPipe[1]] {
            posix_spawn_file_actions_addclose(&actions, fd)
        }
        if let workingDirectory {
            posix_spawn_file_actions_addchdir(&actions, workingDirectory)
        }

        var attributes: posix_spawnattr_t?
        posix_spawnattr_init(&attributes)
        defer { posix_spawnattr_destroy(&attributes) }
        posix_spawnattr_setflags(&attributes, Int16(POSIX_SPAWN_SETPGROUP | POSIX_SPAWN_CLOEXEC_DEFAULT))
        posix_spawnattr_setpgroup(&attributes, 0)

        let env = (environment ?? ProcessInfo.processInfo.environment).map { "\($0.key)=\($0.value)" }
        let argv = [executable] + arguments
        var pid: pid_t = 0
        let status = withCStrings(argv) { cArgs in
            withCStrings(env) { cEnv in
                posix_spawn(&pid, executable, &actions, &attributes, cArgs, cEnv)
            }
        }
        close(inPipe[0]); close(outPipe[1]); close(errPipe[1])
        guard status == 0 else {
            close(inPipe[1]); close(outPipe[0]); close(errPipe[0])
            throw ComputerError(.failed, "Could not start \(executable) (\(String(cString: strerror(status)))).")
        }

        // stdin
        let inFD = inPipe[1]
        if let stdin, !stdin.isEmpty {
            DispatchQueue.global().async {
                stdin.withUnsafeBytes { raw in
                    var offset = 0
                    while offset < raw.count {
                        let n = write(inFD, raw.baseAddress! + offset, raw.count - offset)
                        if n <= 0 { break }
                        offset += n
                    }
                }
                close(inFD)
            }
        } else {
            close(inFD)
        }

        let stdoutReader = PipeReader(fd: outPipe[0], limit: outputLimit)
        let stderrReader = PipeReader(fd: errPipe[0], limit: outputLimit)
        let killer = GroupKiller(pgid: pid)

        let timeoutTask = Task.detached {
            try? await Task.sleep(for: .seconds(timeout))
            if !Task.isCancelled { killer.kill(reason: .timeout) }
        }
        defer { timeoutTask.cancel() }

        let childPid = pid
        let exitCode: Int32 = await withTaskCancellationHandler {
            await withCheckedContinuation { (c: CheckedContinuation<Int32, Never>) in
                DispatchQueue.global().async {
                    var st: Int32 = 0
                    while waitpid(childPid, &st, 0) == -1 && errno == EINTR {}
                    killer.reaped()
                    // Exit status or 128+signal, like a shell.
                    let code: Int32 = (st & 0x7F) == 0 ? (st >> 8) & 0xFF : 128 + (st & 0x7F)
                    c.resume(returning: code)
                }
            }
        } onCancel: {
            killer.kill(reason: .cancelled)
        }
        // The group may still hold the pipes open (a background child); don't wait forever.
        let out = await stdoutReader.finish(grace: 1.0)
        let err = await stderrReader.finish(grace: 1.0)
        return Result(exitCode: exitCode, stdout: out.data, stderr: err.data,
                      timedOut: killer.reason == .timeout, stdoutTruncated: out.truncated,
                      stderrTruncated: err.truncated, cancelled: killer.reason == .cancelled)
    }

    private static func withCStrings<R>(_ strings: [String], _ body: ([UnsafeMutablePointer<CChar>?]) -> R) -> R {
        var ptrs: [UnsafeMutablePointer<CChar>?] = strings.map { strdup($0) }
        ptrs.append(nil)
        defer { ptrs.forEach { free($0) } }
        return body(ptrs)
    }
}

private final class GroupKiller: @unchecked Sendable {
    enum Reason { case timeout, cancelled }
    private let lock = NSLock()
    private let pgid: pid_t
    private var done = false
    private var _reason: Reason?
    var reason: Reason? { lock.withLock { _reason } }

    init(pgid: pid_t) { self.pgid = pgid }

    func kill(reason: Reason) {
        let shouldKill: Bool = lock.withLock {
            guard !done, _reason == nil else { return false }
            _reason = reason
            return true
        }
        guard shouldKill else { return }
        Darwin.kill(-pgid, SIGTERM)
        let pgid = pgid
        DispatchQueue.global().asyncAfter(deadline: .now() + 2) {
            Darwin.kill(-pgid, SIGKILL)
        }
    }

    func reaped() {
        lock.withLock { done = true }
        // Clean up anything the command left running in its group.
        if reason != nil { Darwin.kill(-pgid, SIGKILL) }
    }
}

/// Reads a pipe on a background thread, keeping at most `limit` bytes.
private final class PipeReader: @unchecked Sendable {
    private let lock = NSLock()
    private var data = Data()
    private var truncated = false
    private var finished = false
    private let fd: Int32

    init(fd: Int32, limit: Int) {
        self.fd = fd
        let thread = Thread { [self] in
            var buffer = [UInt8](repeating: 0, count: 65_536)
            while true {
                let n = read(fd, &buffer, buffer.count)
                if n < 0 && errno == EINTR { continue }
                if n <= 0 { break }
                lock.withLock {
                    let room = limit - data.count
                    if room > 0 { data.append(contentsOf: buffer[0..<min(n, room)]) }
                    if n > room { truncated = true }
                }
            }
            close(fd)
            lock.withLock { finished = true }
        }
        thread.stackSize = 256 * 1024
        thread.start()
    }

    /// Waits until the pipe is closed, or at most `grace` seconds, then returns what was read.
    func finish(grace: TimeInterval) async -> (data: Data, truncated: Bool) {
        let deadline = Date().addingTimeInterval(grace)
        while !lock.withLock({ finished }) && Date() < deadline {
            try? await Task.sleep(for: .milliseconds(10))
        }
        return lock.withLock { (data, truncated) }
    }
}
#endif
