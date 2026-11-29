// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/rbferreira/epiak/internal/offsite"
)

// FileOffsite is the off-site copy of backups (spec 040). The secret (the S3 secret access key,
// or the SFTP password or private key) is never in the file: a placeholder keeps the stored one,
// and a new target, or one at a new address or account, needs the value.
type FileOffsite struct {
	Kind   string    `yaml:"kind"` // s3, sftp, or none
	S3     *FileS3   `yaml:"s3,omitempty"`
	SFTP   *FileSFTP `yaml:"sftp,omitempty"`
	Secret Secret    `yaml:"secret,omitempty"`
}

// FileS3 is an S3-compatible target.
type FileS3 struct {
	Endpoint    string `yaml:"endpoint"`
	Region      string `yaml:"region,omitempty"`
	Bucket      string `yaml:"bucket"`
	Prefix      string `yaml:"prefix,omitempty"`
	AccessKeyID string `yaml:"access_key_id"`
	PathStyle   bool   `yaml:"path_style,omitempty"`
}

// FileSFTP is an SFTP target.
type FileSFTP struct {
	Host               string `yaml:"host"`
	Port               int    `yaml:"port,omitempty"`
	Username           string `yaml:"username"`
	Auth               string `yaml:"auth"`
	Directory          string `yaml:"directory"`
	HostKeyFingerprint string `yaml:"host_key_fingerprint"`
}

const offsiteSecretPlaceholder = "backup_offsite/secret"

func fileOffsite(c offsite.Config, secretSet bool) *FileOffsite {
	out := &FileOffsite{Kind: c.Kind}
	switch c.Kind {
	case offsite.KindS3:
		out.S3 = &FileS3{Endpoint: c.S3.Endpoint, Region: c.S3.Region, Bucket: c.S3.Bucket, Prefix: c.S3.Prefix,
			AccessKeyID: c.S3.AccessKeyID, PathStyle: c.S3.PathStyle}
	case offsite.KindSFTP:
		out.SFTP = &FileSFTP{Host: c.SFTP.Host, Port: c.SFTP.Port, Username: c.SFTP.Username, Auth: c.SFTP.Auth,
			Directory: c.SFTP.Directory, HostKeyFingerprint: c.SFTP.HostKeyFingerprint}
	}
	if secretSet {
		out.Secret = Secret{Placeholder: offsiteSecretPlaceholder}
	}
	return out
}

func (s *Service) currentOffsite(ctx context.Context, f *File) error {
	if s.Offsite == nil {
		return nil
	}
	v, err := s.Offsite.Get(ctx)
	if err != nil {
		return err
	}
	if v.Kind != offsite.KindNone {
		f.BackupOffsite = fileOffsite(offsite.Config{Kind: v.Kind, S3: v.S3, SFTP: v.SFTP}, v.SecretSet)
	}
	return nil
}

// planOffsite sets the target as the file has it; with removeMissing, a file without one removes
// it (as does an explicit kind: none). Nothing connects to the target.
func (s *Service) planOffsite(ctx context.Context, in, cur *File, p *plan, removeMissing bool) error {
	if s.Offsite == nil {
		if in.BackupOffsite != nil {
			return fmt.Errorf("%w: this server does not take an off-site backup target", ErrBadFile)
		}
		return nil
	}
	stored, err := s.Offsite.Get(ctx)
	if err != nil {
		return err
	}
	exists := stored.Kind != offsite.KindNone
	p.versions["backup_offsite"] = stored.Version
	want := in.BackupOffsite
	if want == nil || want.Kind == offsite.KindNone {
		if exists && (removeMissing || want != nil) {
			p.diff.Removed = append(p.diff.Removed, Change{Kind: "backup_offsite", Name: "off-site copy"})
			version := stored.Version
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				return s.Offsite.PutTx(ctx, tx, offsite.Input{Kind: offsite.KindNone}, version, "config.import")
			})
		}
		return nil
	}
	input := offsite.Input{Kind: want.Kind}
	if want.S3 != nil {
		input.S3 = &offsite.S3{Endpoint: want.S3.Endpoint, Region: want.S3.Region, Bucket: want.S3.Bucket, Prefix: want.S3.Prefix,
			AccessKeyID: want.S3.AccessKeyID, PathStyle: want.S3.PathStyle}
	}
	if want.SFTP != nil {
		input.SFTP = &offsite.SFTP{Host: want.SFTP.Host, Port: want.SFTP.Port, Username: want.SFTP.Username, Auth: want.SFTP.Auth,
			Directory: want.SFTP.Directory, HostKeyFingerprint: want.SFTP.HostKeyFingerprint}
	}
	if want.Secret.Value != "" {
		v := want.Secret.Value
		input.Secret = &v
	}
	cfg, err := input.Config()
	if err != nil {
		var fe *offsite.FieldError
		if errors.As(err, &fe) {
			return fmt.Errorf("%w: backup_offsite: %w", ErrValidation, err)
		}
		return err
	}
	storedCfg := offsite.Config{Kind: stored.Kind, S3: stored.S3, SFTP: stored.SFTP}
	if input.Secret == nil && (!exists || !stored.SecretSet || !offsite.SameDestination(storedCfg, cfg)) {
		p.diff.MissingSecrets = append(p.diff.MissingSecrets, offsiteSecretPlaceholder)
		return nil
	}
	next := fileOffsite(cfg, true)
	var curOffsite *FileOffsite
	if cur != nil {
		curOffsite = cur.BackupOffsite
	}
	fields := diffAny(curOffsite, next, input.Secret != nil)
	if len(fields) == 0 {
		return nil
	}
	version := int64(0)
	if exists {
		version = stored.Version
		p.diff.Changed = append(p.diff.Changed, Change{Kind: "backup_offsite", Name: "off-site copy", Fields: fields})
	} else {
		p.diff.Added = append(p.diff.Added, Change{Kind: "backup_offsite", Name: "off-site copy"})
	}
	p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
		return s.Offsite.PutTx(ctx, tx, input, version, "config.import")
	})
	return nil
}
