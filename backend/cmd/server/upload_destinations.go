package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nianzhibai/91/backend/internal/api"
	"github.com/nianzhibai/91/backend/internal/catalog"
	"github.com/nianzhibai/91/backend/internal/drives"
	"github.com/nianzhibai/91/backend/internal/drives/localstorage"
	"github.com/nianzhibai/91/backend/internal/drives/localupload"
	"github.com/nianzhibai/91/backend/internal/mediaimport"
)

func normalizeUploadDestinationRef(driveID, dirID string) catalog.RemoteUploadDestination {
	driveID = strings.TrimSpace(driveID)
	if driveID == "" {
		driveID = localupload.DriveID
	}
	dirID = strings.TrimSpace(dirID)
	if dirID == "" {
		dirID = "/"
	}
	return catalog.RemoteUploadDestination{DriveID: driveID, DirID: dirID}
}

func (a *App) resolveRemoteUploadDestination(
	ctx context.Context,
	driveID, dirID string,
) (mediaimport.UploadDestination, error) {
	ref := normalizeUploadDestinationRef(driveID, dirID)
	if ref.DriveID == localupload.DriveID {
		publisher := localupload.New(a.localUploadDir())
		if err := publisher.ValidateUploadDir(ctx, ref.DirID); err != nil {
			return mediaimport.UploadDestination{}, err
		}
		return mediaimport.NewUploadDestination(
			publisher,
			ref.DriveID,
			ref.DirID,
			"应用上传目录",
		), nil
	}

	driveConfig, err := a.cat.GetDrive(ctx, ref.DriveID)
	if err != nil {
		return mediaimport.UploadDestination{}, fmt.Errorf("读取下载目标盘失败: %w", err)
	}
	if driveConfig.Kind != localstorage.Kind {
		return mediaimport.UploadDestination{}, errors.New("当前只支持写入本地存储目录")
	}
	if !parseBoolDefault(strings.TrimSpace(driveConfig.Credentials["allow_upload"]), false) {
		return mediaimport.UploadDestination{}, errors.New("本地存储未开启下载写入")
	}
	if _, ok := a.registry.Get(ref.DriveID); !ok {
		if err := a.ensureDriveAttached(ctx, ref.DriveID); err != nil {
			return mediaimport.UploadDestination{}, err
		}
	}
	drv, ok := a.registry.Get(ref.DriveID)
	if !ok {
		return mediaimport.UploadDestination{}, a.currentDriveNotAttachedError(ctx, ref.DriveID)
	}
	publisher, ok := drv.(drives.LocalFilePublisher)
	if !ok {
		return mediaimport.UploadDestination{}, errors.New("本地存储驱动未提供写入能力")
	}
	if err := publisher.ValidateUploadDir(ctx, ref.DirID); err != nil {
		return mediaimport.UploadDestination{}, err
	}
	label := strings.TrimSpace(driveConfig.Name)
	if label == "" {
		label = ref.DriveID
	}
	if path := publisher.UploadDirLabel(ref.DirID); path != "/" {
		label += " " + path
	}
	return mediaimport.NewUploadDestination(publisher, ref.DriveID, ref.DirID, label), nil
}

func (a *App) defaultRemoteUploadDestination(ctx context.Context) (mediaimport.UploadDestination, error) {
	ref, err := a.cat.GetRemoteUploadDefaultDestination(ctx)
	if err != nil {
		return mediaimport.UploadDestination{}, err
	}
	return a.resolveRemoteUploadDestination(ctx, ref.DriveID, ref.DirID)
}

func (a *App) describeRemoteUploadDestination(
	ctx context.Context,
	ref catalog.RemoteUploadDestination,
) (api.UploadDestinationState, error) {
	ref = normalizeUploadDestinationRef(ref.DriveID, ref.DirID)
	destination, err := a.resolveRemoteUploadDestination(ctx, ref.DriveID, ref.DirID)
	if err != nil {
		return api.UploadDestinationState{}, err
	}
	name := destination.Label
	path := "/"
	if ref.DriveID != localupload.DriveID {
		if driveConfig, getErr := a.cat.GetDrive(ctx, ref.DriveID); getErr == nil && driveConfig != nil {
			name = strings.TrimSpace(driveConfig.Name)
			if name == "" {
				name = ref.DriveID
			}
		}
		if drv, ok := a.registry.Get(ref.DriveID); ok {
			if publisher, ok := drv.(drives.LocalFilePublisher); ok {
				path = publisher.UploadDirLabel(ref.DirID)
			}
		}
	}
	return api.UploadDestinationState{
		DriveID: ref.DriveID,
		DirID:   ref.DirID,
		Name:    name,
		Path:    path,
	}, nil
}

func (a *App) getRemoteUploadDestinationState(ctx context.Context) (api.UploadDestinationState, error) {
	ref, err := a.cat.GetRemoteUploadDefaultDestination(ctx)
	if err != nil {
		return api.UploadDestinationState{}, err
	}
	return a.describeRemoteUploadDestination(ctx, ref)
}

func (a *App) setRemoteUploadDestination(
	ctx context.Context,
	driveID, dirID string,
) (api.UploadDestinationState, error) {
	ref := normalizeUploadDestinationRef(driveID, dirID)
	if _, err := a.resolveRemoteUploadDestination(ctx, ref.DriveID, ref.DirID); err != nil {
		return api.UploadDestinationState{}, err
	}
	if err := a.cat.SetRemoteUploadDefaultDestination(ctx, ref); err != nil {
		return api.UploadDestinationState{}, err
	}
	return a.describeRemoteUploadDestination(ctx, ref)
}

func (a *App) listRemoteUploadDestinations(ctx context.Context) ([]api.UploadDestinationOption, error) {
	options := []api.UploadDestinationOption{{
		DriveID: localupload.DriveID,
		Name:    "应用上传目录",
		Kind:    "local-upload",
		DirID:   "/",
		Path:    "/",
	}}
	driveConfigs, err := a.cat.ListDrives(ctx)
	if err != nil {
		return nil, err
	}
	for _, driveConfig := range driveConfigs {
		if driveConfig == nil || driveConfig.Kind != localstorage.Kind {
			continue
		}
		if !parseBoolDefault(strings.TrimSpace(driveConfig.Credentials["allow_upload"]), false) {
			continue
		}
		if _, err := a.resolveRemoteUploadDestination(ctx, driveConfig.ID, "/"); err != nil {
			continue
		}
		name := strings.TrimSpace(driveConfig.Name)
		if name == "" {
			name = driveConfig.ID
		}
		options = append(options, api.UploadDestinationOption{
			DriveID: driveConfig.ID,
			Name:    name,
			Kind:    driveConfig.Kind,
			DirID:   "/",
			Path:    "/",
		})
	}
	return options, nil
}

func (a *App) listRemoteUploadDestinationDirs(
	ctx context.Context,
	driveID, parentID string,
) ([]api.DriveDirEntry, error) {
	ref := normalizeUploadDestinationRef(driveID, parentID)
	if ref.DriveID == localupload.DriveID {
		return []api.DriveDirEntry{}, nil
	}
	if _, err := a.resolveRemoteUploadDestination(ctx, ref.DriveID, ref.DirID); err != nil {
		return nil, err
	}
	return a.listDriveDirChildren(ctx, ref.DriveID, ref.DirID)
}
