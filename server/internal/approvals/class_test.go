package approvals

import "acorn/internal/domain"

var (
	classReads     = domain.ToolClass{Effect: domain.Reads}
	classWorks     = domain.ToolClass{Effect: domain.Works}
	classRemembers = domain.ToolClass{Effect: domain.Remembers}
	classSteers    = domain.ToolClass{Effect: domain.Steers}
	classGroups    = domain.ToolClass{Effect: domain.Steers, AsksUnlessAutonomous: true}
	classControls  = domain.ToolClass{Effect: domain.Controls}
	classShell     = domain.ToolClass{Effect: domain.RunsShell}
	classScript    = domain.ToolClass{Effect: domain.RunsCode}
	classEmail     = domain.ToolClass{Effect: domain.Sends, Asks: domain.Always}
	classAsUser    = domain.ToolClass{Effect: domain.Sends, Asks: domain.Person}
	classRemoves   = domain.ToolClass{Effect: domain.Deletes, Asks: domain.Person}
	classDeleteBot = domain.ToolClass{Effect: domain.Deletes, Asks: domain.Always}
)
