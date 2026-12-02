package player

import (
	"fmt"
	"io"

	librespot "github.com/devgianlu/go-librespot"
	"github.com/devgianlu/go-librespot/flac"
	"github.com/devgianlu/go-librespot/mp3"
	"github.com/devgianlu/go-librespot/vorbis"
)

// AnalysisHook, when set, is told about every stream the player loads
// (the one starting and the next one prefetched), with a way to open a
// second, independent decoder over the same downloaded, decrypted file.
// spotui decodes it ahead of playback to transcribe the notes; reading it
// only fetches chunks the playback would fetch anyway, and never moves the
// playback. The hook must return quickly.
var AnalysisHook func(uri string, durationMs int64, open func() (librespot.AudioSource, error))

func analysisOpener(log librespot.Logger, decrypted io.ReaderAt, size int64, format AudioFormat) func() (librespot.AudioSource, error) {
	return func() (librespot.AudioSource, error) {
		switch format {
		case AudioFormatOGGVorbis:
			r, meta, err := vorbis.ExtractMetadataPage(log, decrypted, size)
			if err != nil {
				return nil, err
			}
			return vorbis.New(log, r, meta, 1)
		case AudioFormatFLAC:
			return flac.New(log, io.NewSectionReader(decrypted, 0, size), 1)
		case AudioFormatMP3:
			return mp3.New(log, io.NewSectionReader(decrypted, 0, size), 1)
		}
		return nil, fmt.Errorf("unsupported audio format: %v", format)
	}
}
