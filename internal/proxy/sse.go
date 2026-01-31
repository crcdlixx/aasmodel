package proxy

import (
	"bufio"
	"bytes"
	"io"
)

func streamSSEAndTrackUsage(w io.Writer, r io.Reader, alias string, rewriteModel bool) (tokens int64, err error) {
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		line, readErr := br.ReadBytes('\n')
		if len(line) > 0 {
			outLine := line
			if bytes.HasPrefix(line, []byte("data:")) {
				payload := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
				if len(payload) > 0 && !bytes.Equal(payload, []byte("[DONE]")) {
					if t, ok := extractUsageTokens(payload); ok {
						tokens = t
					}
					if rewriteModel {
						if b2, ok := rewriteJSONModel(payload, alias); ok {
							outLine = append(append([]byte(nil), []byte("data: ")...), b2...)
							outLine = append(outLine, '\n')
						}
					}
				}
			}
			_, _ = w.Write(outLine)
			if f, ok := w.(interface{ Flush() }); ok && f != nil {
				f.Flush()
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				return tokens, nil
			}
			return tokens, readErr
		}
	}
}
