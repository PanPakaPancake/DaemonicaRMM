package gateway

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	pb "github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/gen/agentv1"
	"github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server/pki"
)

const maxMessageBytes = 1 << 20

// identityFromState: nur ein durch TLS verifiziertes Client-Zertifikat zählt.
func identityFromState(cs *tls.ConnectionState) (pki.Identity, error) {
	if cs == nil || len(cs.VerifiedChains) == 0 || len(cs.VerifiedChains[0]) == 0 {
		return pki.Identity{}, errors.New("no verified client certificate")
	}
	return pki.IdentityFrom(cs.VerifiedChains[0][0])
}

// ---------------------------------------------------------------- gRPC

type grpcConn struct {
	stream grpc.BidiStreamingServer[pb.AgentMessage, pb.ServerMessage]
}

func (g grpcConn) Send(m *pb.ServerMessage) error  { return g.stream.Send(m) }
func (g grpcConn) Recv() (*pb.AgentMessage, error) { return g.stream.Recv() }
func (g grpcConn) Close(string)                    {}

type grpcGateway struct {
	pb.UnimplementedAgentGatewayServiceServer
	hub *Hub
}

func (s grpcGateway) Session(stream grpc.BidiStreamingServer[pb.AgentMessage, pb.ServerMessage]) error {
	p, ok := peer.FromContext(stream.Context())
	if !ok {
		return status.Error(codes.Unauthenticated, "no peer")
	}
	info, ok := p.AuthInfo.(credentials.TLSInfo)
	if !ok {
		return status.Error(codes.Unauthenticated, "no tls")
	}
	ident, err := identityFromState(&info.State)
	if err != nil {
		return status.Error(codes.Unauthenticated, err.Error())
	}
	// Header sofort senden: Clients (z. B. tonic) warten beim Aufbau eines
	// bidirektionalen Streams auf die Antwort-Header, bevor sie Daten schicken.
	if err := stream.SendHeader(metadata.MD{}); err != nil {
		return err
	}
	err = s.hub.Serve(stream.Context(), ident, "grpc", grpcConn{stream})
	if errors.Is(err, ErrRejected) {
		return status.Error(codes.PermissionDenied, "rejected")
	}
	return nil
}

type grpcEnroll struct {
	pb.UnimplementedEnrollmentServiceServer
	enr *Enroller
}

func (s grpcEnroll) Enroll(_ context.Context, r *pb.EnrollRequest) (*pb.EnrollResponse, error) {
	resp, err := s.enr.Enroll(r)
	if err != nil {
		return nil, status.Error(codes.PermissionDenied, err.Error())
	}
	return resp, nil
}

func NewGRPCServer(hub *Hub, enr *Enroller, tlsCfg *tls.Config) *grpc.Server {
	cfg := tlsCfg.Clone()
	cfg.NextProtos = []string{"h2"}
	srv := grpc.NewServer(
		grpc.Creds(credentials.NewTLS(cfg)),
		grpc.MaxRecvMsgSize(maxMessageBytes),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 5 * time.Second, PermitWithoutStream: true}),
	)
	pb.RegisterAgentGatewayServiceServer(srv, grpcGateway{hub: hub})
	pb.RegisterEnrollmentServiceServer(srv, grpcEnroll{enr: enr})
	return srv
}

// ---------------------------------------------------------------- WebSocket-Fallback
// Kein gRPC-Web: eigene, schlanke Rahmung. Je Binary-Frame genau eine
// serialisierte AgentMessage bzw. ServerMessage. Text-Frames sind ein Protokollfehler.

type wsConn struct {
	ctx context.Context
	c   *websocket.Conn
}

func (w wsConn) Send(m *pb.ServerMessage) error {
	b, err := proto.Marshal(m)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(w.ctx, 10*time.Second)
	defer cancel()
	return w.c.Write(ctx, websocket.MessageBinary, b)
}

func (w wsConn) Recv() (*pb.AgentMessage, error) {
	typ, b, err := w.c.Read(w.ctx)
	if err != nil {
		return nil, err
	}
	if typ != websocket.MessageBinary {
		return nil, errors.New("ws: text frames not allowed")
	}
	m := &pb.AgentMessage{}
	return m, proto.Unmarshal(b, m)
}

func (w wsConn) Close(reason string) { _ = w.c.Close(websocket.StatusNormalClosure, reason) }

func NewWSHandler(hub *Hub, enr *Enroller) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/agent", func(rw http.ResponseWriter, r *http.Request) {
		ident, err := identityFromState(r.TLS)
		if err != nil {
			http.Error(rw, "client certificate required", http.StatusUnauthorized)
			return
		}
		c, err := websocket.Accept(rw, r, nil)
		if err != nil {
			return
		}
		c.SetReadLimit(maxMessageBytes)
		ctx := r.Context()
		_ = hub.Serve(ctx, ident, "ws", wsConn{ctx: ctx, c: c})
		c.CloseNow()
	})
	// Enrollment auch über den Fallback-Port, damit Agents hinter HTTP/2-blockierenden
	// Proxys überhaupt registriert werden können. Eine Nachricht hin, eine zurück.
	mux.HandleFunc("GET /v1/enroll", func(rw http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(rw, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		c.SetReadLimit(64 << 10)
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		typ, b, err := c.Read(ctx)
		if err != nil || typ != websocket.MessageBinary {
			return
		}
		req := &pb.EnrollRequest{}
		if proto.Unmarshal(b, req) != nil {
			return
		}
		resp, err := enr.Enroll(req)
		if err != nil {
			_ = c.Close(websocket.StatusPolicyViolation, "enrollment rejected")
			return
		}
		out, _ := proto.Marshal(resp)
		_ = c.Write(ctx, websocket.MessageBinary, out)
		_ = c.Close(websocket.StatusNormalClosure, "")
	})
	return mux
}

func NewWSServer(h http.Handler, tlsCfg *tls.Config) *http.Server {
	cfg := tlsCfg.Clone()
	cfg.NextProtos = []string{"http/1.1"}
	return &http.Server{Handler: h, TLSConfig: cfg, ReadHeaderTimeout: 10 * time.Second,
		BaseContext: func(net.Listener) context.Context { return context.Background() }}
}
