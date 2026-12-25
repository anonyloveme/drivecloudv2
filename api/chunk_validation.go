package api

import (
	"errors"
	"strconv"
)

const maxUploadChunkSize int64 = 50 * 1024 * 1024

// validUploadTaskID keeps client-chosen IDs safe as literal filenames and glob
// components. Normal UUIDs and existing torrent_<timestamp> IDs remain valid.
func validUploadTaskID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z') && !(c >= 'A' && c <= 'Z') &&
			!(c >= '0' && c <= '9') && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

// validateChunkGeometry ensures every acknowledged chunk corresponds to the exact
// expected segment of the declared file. The division avoids integer-overflow
// bugs from (size+chunkSize-1). A zero-byte file has one empty chunk.
func validateChunkGeometry(index, count int, rawChunkSize, rawTotalSize string, actualSize int64) (offset, chunkSize, totalSize int64, err error) {
	chunkSize, err = strconv.ParseInt(rawChunkSize, 10, 64)
	if err != nil || chunkSize <= 0 || chunkSize > maxUploadChunkSize {
		return 0, 0, 0, errors.New("invalid_chunk_size")
	}
	totalSize, err = strconv.ParseInt(rawTotalSize, 10, 64)
	if err != nil || totalSize < 0 || index < 0 || index >= count {
		return 0, 0, 0, errors.New("invalid_total_size_or_index")
	}
	expectedCount := totalSize / chunkSize
	if totalSize%chunkSize != 0 || expectedCount == 0 {
		expectedCount++
	}
	if int64(count) != expectedCount {
		return 0, 0, 0, errors.New("invalid_total_chunks")
	}
	offset = int64(index) * chunkSize // index < expectedCount, so offset <= totalSize
	expectedSize := totalSize - offset
	if expectedSize > chunkSize {
		expectedSize = chunkSize
	}
	if actualSize != expectedSize {
		return 0, 0, 0, errors.New("chunk_length_mismatch")
	}
	return offset, chunkSize, totalSize, nil
}
