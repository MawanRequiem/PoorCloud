package vercel

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var (
	ErrRecoveryAmbiguous    = errors.New("recovery_ambiguous: multiple matching deployments found on Vercel with this operation metadata; manual reconciliation required")
	ErrRecoveryInconclusive = errors.New("recovery_inconclusive: no matching deployment found on Vercel; deployment indexing may lag, check again later")
	ErrRecoveryTimeout      = errors.New("recovery_unknown: remote listing reached 30-second deadline or pagination limit without finding a conclusive match")
)

type ReconcileOptions struct {
	Token             string
	ProviderProjectID string
	ProviderTeamID    string
	OperationID       string
	LocalProjectID    string
	Target            string
	Branch            string
	Source            GitSource
	CreatedAt         time.Time
	ArtifactID        string
}

// ReconcileRemoteDeployment performs a read-only search across Vercel deployments
// to find an existing deployment matching the exact operation metadata and source identity.
// It follows pagination up to 10 pages (max 1,000 records) or a 30-second deadline.
func ReconcileRemoteDeployment(ctx context.Context, client *VercelClient, opts ReconcileOptions) (*VercelDeployment, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if client == nil {
		client = defaultClient
	}
	if opts.CreatedAt.IsZero() || opts.ProviderProjectID == "" || opts.OperationID == "" || opts.LocalProjectID == "" {
		return nil, ErrRecoveryInconclusive
	}
	if opts.Source.Type != "" && (opts.Branch == "" || opts.Source.Ref != opts.Branch) {
		return nil, ErrRecoveryInconclusive
	}
	if opts.Source.Type == "" && opts.ArtifactID == "" {
		return nil, ErrRecoveryInconclusive
	}
	// Cover transmission/indexing clock skew without searching unrelated history.
	since := opts.CreatedAt.Add(-5 * time.Minute).UnixMilli()
	upper := opts.CreatedAt.Add(15 * time.Minute).UnixMilli()

	searchCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	const maxPages = 10
	const pageSize = 100

	var matches []VercelDeployment
	until := upper
	totalRecords := 0
	complete := false

	for page := 0; page < maxPages && totalRecords < 1000; page++ {
		select {
		case <-searchCtx.Done():
			return nil, fmt.Errorf("%w: %v", ErrRecoveryTimeout, searchCtx.Err())
		default:
		}

		res, err := client.ListDeployments(searchCtx, opts.Token, opts.ProviderProjectID, opts.ProviderTeamID, pageSize, until, since)
		if err != nil {
			return nil, fmt.Errorf("failed to list deployments for recovery: %w", err)
		}

		if len(res.Deployments) == 0 {
			complete = res.Pagination.Next == 0
			break
		}

		for i := range res.Deployments {
			d := res.Deployments[i]
			totalRecords++
			if totalRecords > 1000 {
				return nil, ErrRecoveryTimeout
			}

			if d.Meta == nil {
				continue
			}
			// Exact correlation metadata matching
			if d.Meta["localcloud_op_id"] != opts.OperationID || d.Meta["localcloud_app_id"] != opts.LocalProjectID {
				continue
			}

			// Metadata only locates candidates. The scoped detail must confirm
			// project, target, creation time and actual Git repository/ref.
			if d.DeploymentID() == "" {
				continue
			}
			detail, err := client.recoveryDeployment(searchCtx, opts.Token, d.DeploymentID(), opts.ProviderTeamID)
			if err != nil {
				return nil, fmt.Errorf("recovery detail unavailable: %w", err)
			}
			created := detail.CreatedAt
			if created == 0 {
				created = detail.Created
			}
			target := detail.Target
			if target == "" {
				target = "preview"
			}
			if detail.DeploymentID() != d.DeploymentID() || detail.ProjectID != opts.ProviderProjectID || target != opts.Target || created < since || created > upper || detail.Meta["localcloud_op_id"] != opts.OperationID || detail.Meta["localcloud_app_id"] != opts.LocalProjectID {
				continue
			}
			if opts.Source.Type != "" {
				if detail.GitSource == nil || detail.GitSource.Ref == "" {
					continue
				}
				link := detail.GitSource.VercelProjectLink
				if link.Type == "bitbucket" {
					link.UUID = detail.GitSource.RepoUUID
				}
				actual, err := GitSourceFromLink(&link, detail.GitSource.Ref)
				if err != nil || actual != opts.Source {
					continue
				}
			} else if detail.GitSource != nil || detail.Meta["localcloud_artifact_id"] != opts.ArtifactID {
				continue
			}
			matches = append(matches, *detail)
		}

		if res.Pagination.Next == 0 || res.Pagination.Next < since {
			complete = true
			break
		}
		if res.Pagination.Next >= until {
			return nil, ErrRecoveryTimeout
		}
		until = res.Pagination.Next
	}
	if searchCtx.Err() != nil || !complete {
		return nil, ErrRecoveryTimeout
	}

	if len(matches) == 1 {
		match := matches[0]
		return &match, nil
	}
	if len(matches) > 1 {
		return nil, ErrRecoveryAmbiguous
	}
	return nil, ErrRecoveryInconclusive
}
