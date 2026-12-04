package core

import (
	"errors"
	"io"
	"io/fs"
)

func readFilePreview(file fs.File, info fs.FileInfo, maxBytes int64) (data []byte, err error) {
	defer func() {
		if closeErr := file.Close(); err == nil && closeErr != nil {
			data, err = nil, closeErr
		}
	}()
	if info.Size() < 0 || info.Size() > maxBytes {
		return nil, errors.New("file exceeds preview size limit")
	}
	data, err = io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, errors.New("file exceeds preview size limit")
	}
	return data, nil
}
