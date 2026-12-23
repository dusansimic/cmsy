package server

import (
	"context"
	"errors"

	"buf.build/go/protovalidate"
	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"google.golang.org/protobuf/proto"
)

// validateRequests checks each request against the rules in the proto files.
//
// connectrpc.com/validate does the same, but it also brings connect-go v1 into
// the binary.
func validateRequests(next connect.ServerFunc) connect.ServerFunc {
	return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
		return next(ctx, spec, validatingStream{stream})
	}
}

type validatingStream struct{ connect.ServerStream }

func (s validatingStream) Receive(msg any) error {
	if err := s.ServerStream.Receive(msg); err != nil {
		return err
	}
	message, ok := msg.(proto.Message)
	if !ok {
		return errors.New("the request is not a proto message")
	}
	err := protovalidate.Validate(message)
	invalid, ok := errors.AsType[*protovalidate.ValidationError](err)
	if !ok {
		return err
	}
	// The message of a violation names the field and the rule, not the value.
	result := connect.NewError(connect.CodeInvalidArgument, invalid.Error())
	if detail, err := connectproto.NewErrorDetail(invalid.ToProto()); err == nil {
		result = result.WithDetail(detail)
	}
	return result
}
