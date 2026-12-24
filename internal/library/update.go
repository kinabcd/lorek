package library

// UpdateMode is what is done by itself about what an online source adds
// (spec §8.5).
type UpdateMode string

const (
	// UpdateOff leaves the source alone.
	UpdateOff UpdateMode = "off"
	// UpdateCatalog keeps the chapter list up to date: new chapters appear
	// as online units, and new volumes as books of them.
	UpdateCatalog UpdateMode = "catalog"
	// UpdateDownload does that and downloads the new chapters.
	UpdateDownload UpdateMode = "download"
)

// Valid reports whether m is one of the modes.
func (m UpdateMode) Valid() bool {
	return m == UpdateOff || m == UpdateCatalog || m == UpdateDownload
}

// UpdateModeOf is the mode that files store as two flags. With neither, as
// in files from before there was UpdateCatalog, new chapters are downloaded.
func UpdateModeOf(noUpdate, noDownload bool) UpdateMode {
	switch {
	case noUpdate:
		return UpdateOff
	case noDownload:
		return UpdateCatalog
	}
	return UpdateDownload
}

// flags is the reverse of UpdateModeOf.
func (m UpdateMode) flags() (noUpdate, noDownload bool) {
	return m == UpdateOff, m == UpdateCatalog
}

// UpdateMode is what is done about new chapters of the book.
func (o *Origin) UpdateMode() UpdateMode { return UpdateModeOf(o.NoAutoUpdate, o.NoAutoDownload) }

func (o *Origin) setUpdateMode(m UpdateMode) { o.NoAutoUpdate, o.NoAutoDownload = m.flags() }

// UpdateMode is what is done about new volumes of the remote series.
func (f *Follow) UpdateMode() UpdateMode { return UpdateModeOf(f.NoAutoUpdate, f.NoAutoDownload) }

// SetUpdateMode changes what is done about new volumes.
func (f *Follow) SetUpdateMode(m UpdateMode) { f.NoAutoUpdate, f.NoAutoDownload = m.flags() }
