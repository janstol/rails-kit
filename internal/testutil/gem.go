package testutil

// VariantLockfiles returns the same locked specs in both declaration orders.
func VariantLockfiles() []string {
	const header = `GEM
  remote: https://rubygems.org/
  specs:
    mini_portile2 (2.8.8)
`
	const ruby = `    nokogiri (1.18.0)
      mini_portile2 (~> 2.8.2)
      racc (~> 1.4)
`
	const linux = `    nokogiri (1.18.0-x86_64-linux)
      racc (~> 1.4)
`
	const footer = `    racc (1.8.1)

PLATFORMS
  ruby
  x86_64-linux

DEPENDENCIES
  nokogiri
`
	return []string{header + ruby + linux + footer, header + linux + ruby + footer}
}
