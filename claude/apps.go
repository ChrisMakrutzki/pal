package claude

import "github.com/ChrisMakrutzki/pal/host"

// App is what finding and restarting claudes needs from the terminal app h.
func App(h host.Host) (Terminals, error) { return host.ProgramsFor(h) }
