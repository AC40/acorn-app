package botlimits

import "fmt"

// Code names a limit in the thread of a bot.
type Code string

const (
	OverMemory       Code = "limit_memory"
	TooManyProcesses Code = "limit_processes"
	OverDisk         Code = "limit_disk"      // a warning
	DiskStop         Code = "limit_disk_stop" // the programs were stopped
)

// Event is something a limit did.
type Event struct {
	BotID string
	Code  Code
	// Text is for the thread, Bot for the bot.
	Text, Bot string
}

// reached is a limit that a bot came to.
type reached struct {
	code    Code
	limit   int64
	program string // the one that was stopped, "" = not known
	// machineFull: the memory of the whole machine was used up, not the limit.
	machineFull bool
}

// words says it to the user and to the bot with this name.
func (r reached) words(name string) (user, bot string) {
	which := "the largest program"
	if r.program != "" {
		which += " (" + r.program + ")"
	}
	switch {
	case r.code == OverMemory && r.machineFull:
		return fmt.Sprintf("The server ran out of memory, so it stopped %s of %s.", which, name),
			"The server ran out of memory and stopped " + which + " of yours. Use less memory at once."
	case r.code == OverMemory:
		return fmt.Sprintf("The programs of %s needed more than %s of memory, so the server stopped %s. You can change this under Limits in the bot’s settings.", name, size(r.limit), which),
			fmt.Sprintf("Your programs needed more than your limit of %s of memory, so the server stopped %s. Do the work in smaller parts, or tell the user that the limit is too low for it.", size(r.limit), which)
	case r.code == TooManyProcesses:
		return fmt.Sprintf("The programs of %s reached the limit of %d processes. You can change this under Limits in the bot’s settings.", name, r.limit),
			fmt.Sprintf("Your programs reached your limit of %d processes at the same time. End the ones you do not need, or start fewer.", r.limit)
	case r.code == OverDisk:
		return fmt.Sprintf("The folder of %s is now larger than %s.", name, size(r.limit)),
			fmt.Sprintf("Your home folder is now larger than %s. Delete what is not needed, and ask the user before you delete anything of value.", size(r.limit))
	}
	return fmt.Sprintf("The folder of %s is larger than its limit of %s and was still growing, so the server stopped the bot’s programs.", name, size(r.limit)),
		fmt.Sprintf("Your home folder is larger than your limit of %s and was still growing, so the server stopped all your programs. You can delete files; ask the user before you delete anything of value.", size(r.limit))
}
