package server

const canRestart = false

func writable(string) bool { return false }

func (s *Server) restart() {}
