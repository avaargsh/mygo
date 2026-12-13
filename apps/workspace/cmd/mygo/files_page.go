package main

const filesPageSize = 100

// filesPageBounds returns the clamped zero-based page and its half-open range.
// count is the number of entries in a successfully published snapshot.
func filesPageBounds(page, count int) (int, int, int) {
	if count <= 0 {
		return 0, 0, 0
	}
	page = max(0, min(page, (count-1)/filesPageSize))
	start := page * filesPageSize
	return page, start, min(start+filesPageSize, count)
}

func filesPageAfterListing(page, count int, reset bool) int {
	if reset {
		return 0
	}
	page, _, _ = filesPageBounds(page, count)
	return page
}
