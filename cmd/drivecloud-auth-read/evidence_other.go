//go:build !linux

package main

func verifyEvidence(leaseRequest) bool { return false }
