package domain

type BotLimits struct {
	Memory    *int64 `json:"memory,omitempty"`
	Processes *int64 `json:"processes,omitempty"`
	CPU       *int64 `json:"cpu,omitempty"`
	Disk      *int64 `json:"disk,omitempty"`
	DiskStop  *bool  `json:"diskStop,omitempty"`
}

func (l BotLimits) Empty() bool { return l == BotLimits{} }

func (l BotLimits) Over(below BotLimits) BotLimits {
	if l.Memory == nil {
		l.Memory = below.Memory
	}
	if l.Processes == nil {
		l.Processes = below.Processes
	}
	if l.CPU == nil {
		l.CPU = below.CPU
	}
	if l.Disk == nil {
		l.Disk = below.Disk
	}
	if l.DiskStop == nil {
		l.DiskStop = below.DiskStop
	}
	return l
}

const (
	MinBotMemory    = 512 << 20
	MinBotProcesses = 64
	MinBotCPU       = 5
	MinBotDisk      = 100 << 20
)

func (l BotLimits) Problem() string {
	low := func(v *int64, least int64) bool { return v != nil && *v != 0 && *v < least }
	switch {
	case low(l.Memory, MinBotMemory):
		return "a bot needs at least 512 MB of memory (0 is no limit)"
	case low(l.Processes, MinBotProcesses):
		return "a bot needs at least 64 processes (0 is no limit)"
	case low(l.CPU, MinBotCPU) || l.CPU != nil && *l.CPU > 100:
		return "the processor limit is between 5 and 100 percent (0 is no limit)"
	case low(l.Disk, MinBotDisk):
		return "the disk limit is at least 100 MB (0 is no limit)"
	}
	return ""
}
