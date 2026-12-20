package server

import (
	"io"
	"os"

	"github.com/Tensai75/nntpPool"
	"github.com/torrin-app/torrin/shared/usenet/download"
	"github.com/torrin-app/torrin/shared/usenet/nzb"
	"github.com/torrin-app/torrin/shared/usenet/par2repair"
)

var (
	par2RepairOn = os.Getenv("PAR2_REPAIR_ENABLED") == "true"
	par2Patches  = par2repair.NewMemStore(0)
)

// attachRepair wires background par2 repair into a direct-stream reader so a
// release with missing articles reconstructs them from its own recovery set and
// serves the repaired segments on re-seek. Off unless PAR2_REPAIR_ENABLED=true.
// The repair owns its own provider pool (it outlives this request), acquired via
// the same shared credentials.
func (s *Server) attachRepair(reader io.ReaderAt, parsed *nzb.NZB, infoHash string, creds []download.Credentials) {
	if !par2RepairOn {
		return
	}
	fr, ok := reader.(*download.FileReaderAt)
	if !ok {
		return
	}
	vf, ok := download.Streamable(parsed)
	if !ok {
		return
	}
	grp := download.GroupOf(vf)
	fr.SetRepairer(par2repair.New(parsed, vf, infoHash, par2repair.Deps{
		Acquire: func() ([]nntpPool.ConnectionPool, func(), error) { return download.AcquireSharedMulti(creds) },
		Group:   grp,
		Store:   par2Patches,
	}))
}
