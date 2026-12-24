//go:build production

package main

import "time"

const updateDelay = 20 * time.Second

func updateSource() (base, key string, local bool) { return published.Updates, published.Key, false }

func browserArgs() []string { return nil }

func phoneHost() string { return "" } // every local network

func registryRoot() string { return "" }

func localTorrents() bool { return false }
