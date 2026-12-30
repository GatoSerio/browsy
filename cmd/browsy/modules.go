package main

// The modules compiled into this build (docs/modules.md). Each registers
// itself; BROWSY_MODULES turns them on.
import (
	_ "github.com/GatoSerio/browsy/internal/modules/books"
	_ "github.com/GatoSerio/browsy/internal/modules/movies"
	_ "github.com/GatoSerio/browsy/internal/modules/music"
)
