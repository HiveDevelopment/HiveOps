package plugin

// Catalog lists the plugins that come with HiveOps. Every one is off until an
// owner turns it on for a server.
func Catalog() []Definition { return []Definition{textCommands} }
