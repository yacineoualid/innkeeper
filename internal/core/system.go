// SPDX-License-Identifier: AGPL-3.0-only

package core

import (
	"context"

	"google.golang.org/protobuf/types/known/timestamppb"

	systemv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/system/v1"
	"github.com/yacineoualid/innkeeper/internal/version"
)

// systemService implements innkeeper.system.v1.SystemService.
type systemService struct{}

func (systemService) GetVersion(context.Context, *systemv1.GetVersionRequest) (*systemv1.GetVersionResponse, error) {
	info := version.Get()
	res := &systemv1.GetVersionResponse{
		Version:   info.Version,
		Commit:    info.Commit,
		GoVersion: info.GoVersion,
		Platform:  info.Platform,
	}
	if !info.BuildTime.IsZero() {
		res.BuildTime = timestamppb.New(info.BuildTime)
	}
	return res, nil
}
