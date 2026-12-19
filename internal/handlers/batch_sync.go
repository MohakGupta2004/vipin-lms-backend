package handlers

// syncBatchesOn reads the optional syncBatches flag of a create request. When it is left out, the
// content is also added to the other live batches by default.
func syncBatchesOn(v *bool) bool {
	if v == nil {
		return true
	}
	return *v
}
