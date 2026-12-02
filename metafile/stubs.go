package metafile

type plusState struct{ gdiOff bool }

func (e *emfInterp) plusRecords(data []byte) {}

func parseWMF(data []byte, cfg *readConfig) (*Document, error) { return nil, formatErr("wmf not yet") }
func wmfInfo(data []byte) (Info, error)                        { return Info{}, formatErr("wmf not yet") }
