package main

import "github.com/MrBaoquan/himind-extensions/internal/mediadownload"

// Playlist jobs keep their own data and use the shared transfer implementation.
func main() { mediadownload.RunCLI() }
