package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"forge-server/internal/domain"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ReleaseRepository struct {
	pool *pgxpool.Pool
}

type releaseRecordRow interface {
	Scan(dest ...any) error
}

func NewReleaseRepository(pool *pgxpool.Pool) *ReleaseRepository {
	return &ReleaseRepository{pool: pool}
}

func (r *ReleaseRepository) CreateRelease(ctx context.Context, input domain.ReleaseCreateInput) (domain.ReleaseRecord, domain.ReleaseRoute, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, fmt.Errorf("begin create release: %w", err)
	}
	defer rollbackMigration(ctx, tx)

	tenantID, err := tenantFilter(ctx)
	if err != nil {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, err
	}
	// environment 是构建记录上的环境 ID，下面的语句都按 ID 比较。
	var moduleID string
	var environment string
	var artifactKey string
	var artifactURL string
	var runtimeVersion string
	var buildStatus domain.BuildStatus
	var build releaseCapabilityBuild
	var requireSigned, signed bool
	if err := tx.QueryRow(ctx, `
		select br.module_id, br.environment_id, br.artifact_key, br.artifact_url, br.runtime_version, br.status,
			m.kind, coalesce(m.common_module_id, ''), br.provided_capabilities, br.required_capabilities,
			a.require_signed_releases, br.signature <> ''
		from build_records br
		join modules m on m.id = br.module_id
		join applications a on a.id = m.application_id
		where br.id = $1 and ($2::text = '' or m.tenant_id = $2)
		for update of br
	`, input.BuildRecordID, tenantID).Scan(&moduleID, &environment, &artifactKey, &artifactURL, &runtimeVersion, &buildStatus,
		&build.moduleKind, &build.commonModuleID, &build.provides, &build.requires, &requireSigned, &signed); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ReleaseRecord{}, domain.ReleaseRoute{}, domain.ErrBuildRecordNotFound
		}
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, fmt.Errorf("query release build record: %w", err)
	}
	if buildStatus != domain.BuildStatusSucceeded || artifactKey == "" {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, domain.ErrInvalidReleaseInput
	}
	// 应用要求签名时拒绝未签名构建，回滚也走这里，见 docs/artifact-signing.md 第 6 节。
	if requireSigned && !signed {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, domain.ErrReleaseBuildUnsigned
	}
	if input.Channel != "" {
		// for share 与删除渠道时的 for update 互斥：渠道删除和发布不会并发，删除时的"没有生效发布"检查才可靠。
		var registered bool
		if err := tx.QueryRow(ctx, `
			select exists(
				select 1
				from application_channels ch
				join modules m on m.application_id = ch.application_id
				where m.id = $1 and ch.code = $2
				for share of ch
			)
		`, moduleID, input.Channel).Scan(&registered); err != nil {
			return domain.ReleaseRecord{}, domain.ReleaseRoute{}, fmt.Errorf("query release channel: %w", err)
		}
		if !registered {
			return domain.ReleaseRecord{}, domain.ReleaseRoute{}, domain.ErrReleaseChannelNotFound
		}
	}

	var createdByExists bool
	if err := tx.QueryRow(ctx, `
		select exists(select 1 from users where id = $1)
	`, input.CreatedByUserID).Scan(&createdByExists); err != nil {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, fmt.Errorf("query release creator: %w", err)
	}
	if !createdByExists {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, domain.ErrInvalidReleaseInput
	}

	routeType := releaseRouteTypeForInput(input)
	build.id, build.moduleID, build.environment, build.runtimeVersion, build.channel = input.BuildRecordID, moduleID, environment, runtimeVersion, input.Channel
	if err := checkReleaseCapabilities(ctx, tx, build); err != nil {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, err
	}

	found, err := activeReleaseExistsForBuild(
		ctx,
		tx,
		input.BuildRecordID,
		moduleID,
		environment,
		runtimeVersion,
		input.Channel,
		routeType,
	)
	if err != nil {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, err
	}
	if found {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, domain.ErrReleaseAlreadyActive
	}
	if routeType == domain.ReleaseRouteTypePercentage {
		exists, err := activeReleaseRouteExists(ctx, tx, moduleID, environment, runtimeVersion, input.Channel, routeType)
		if err != nil {
			return domain.ReleaseRecord{}, domain.ReleaseRoute{}, err
		}
		if exists {
			return domain.ReleaseRecord{}, domain.ReleaseRoute{}, domain.ErrInvalidReleaseInput
		}
	}

	releaseID := newReleaseID()
	if _, err := tx.Exec(ctx, `
		insert into release_records (
			id,
			module_id,
			environment_id,
			build_record_id,
			release_type,
			gray_strategy,
			gray_percentage,
			expires_at,
			status,
			artifact_key,
			artifact_url,
			description,
			created_by_user_id,
			channel,
			update_mode
		) values (
			$1,
			$2,
			$3,
			$4,
			$5,
			$6,
			$7,
			$8,
			'active',
			$9,
			$10,
			$11,
			$12,
			$13,
			coalesce(nullif($14, ''), (select default_update_mode from environments where id = $3))
		)
	`, releaseID, moduleID, environment, input.BuildRecordID, input.ReleaseType, input.GrayStrategy, input.GrayPercentage, nil, artifactKey, artifactURL, input.Description, input.CreatedByUserID, input.Channel, string(input.UpdateMode)); err != nil {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, fmt.Errorf("insert release record: %w", err)
	}
	// 为新构建排队生成相对最近几次发布构建的差分补丁，由 worker 异步生成，见 docs/client-protocol.md 第 6 节。
	if err := enqueueArtifactPatchJobs(ctx, tx, releaseID, input.BuildRecordID, moduleID, environment, runtimeVersion); err != nil {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, err
	}

	// 新发布只替换同一渠道、同一 runtime_version 下的路由，其他渠道和运行时版本的客户端不受影响。
	// 比例灰度替换旧的比例灰度；全量同时结束进行中的比例灰度，否则分到灰度桶的用户会一直拿旧的灰度构建。
	replacedReleaseIDs, err := queryReleaseIDs(ctx, tx, `
		with deactivated_routes as (
			update release_routes
			set status = 'inactive', updated_at = now()
			where module_id = $1
				and environment_id = $2
				and runtime_version = $4
				and channel = $5
				and (route_type = $3 or ($3 = 'default' and route_type = 'percentage'))
				and status = 'active'
			returning release_id
		)
		update release_records rr
		set status = 'inactive', updated_at = now()
		from deactivated_routes
		where rr.id = deactivated_routes.release_id
		returning rr.id::text
	`, moduleID, environment, routeType, runtimeVersion, input.Channel)
	if err != nil {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, fmt.Errorf("deactivate previous release route: %w", err)
	}

	routeID := newReleaseRouteID()
	if _, err := tx.Exec(ctx, `
		insert into release_routes (
			id,
			module_id,
			environment_id,
			release_id,
			runtime_version,
			route_type,
			status,
			created_by_user_id,
			channel
		) values (
			$1,
			$2,
			$3,
			$4,
			$7,
			$5,
			'active',
			$6,
			$8
		)
	`, routeID, moduleID, environment, releaseID, routeType, input.CreatedByUserID, runtimeVersion, input.Channel); err != nil {
		if isCheckViolation(err) || isUniqueViolation(err) || isForeignKeyViolation(err) {
			return domain.ReleaseRecord{}, domain.ReleaseRoute{}, domain.ErrInvalidReleaseInput
		}
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, fmt.Errorf("insert release route: %w", err)
	}

	createdDetail := map[string]any{"releaseType": input.ReleaseType, "buildRecordId": input.BuildRecordID, "runtimeVersion": runtimeVersion, "channel": input.Channel}
	if input.UpdateMode != "" {
		createdDetail["updateMode"] = input.UpdateMode
	}
	if input.ReleaseType == domain.ReleaseTypeGray {
		createdDetail["grayPercentage"] = input.GrayPercentage
	}
	if input.Rollout != nil {
		if _, err := tx.Exec(ctx, `
			insert into release_rollouts (release_id, steps, interval_minutes, current_step, status, next_step_at)
			values ($1, $2, $3, 0, 'running', now() + make_interval(mins => $3))
		`, releaseID, input.Rollout.Steps, input.Rollout.IntervalMinutes); err != nil {
			if isCheckViolation(err) {
				return domain.ReleaseRecord{}, domain.ReleaseRoute{}, domain.ErrInvalidReleaseRollout
			}
			return domain.ReleaseRecord{}, domain.ReleaseRoute{}, fmt.Errorf("insert release rollout: %w", err)
		}
		createdDetail["rolloutSteps"] = input.Rollout.Steps
		createdDetail["rolloutIntervalMinutes"] = input.Rollout.IntervalMinutes
	}
	if input.RollbackFromReleaseID != "" {
		createdDetail["rollbackFromReleaseId"] = input.RollbackFromReleaseID
	}
	if err := insertReleaseEvent(ctx, tx, releaseID, domain.ReleaseEventCreated, createdDetail, input.CreatedByUserID); err != nil {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, err
	}
	for _, replacedID := range replacedReleaseIDs {
		if err := insertReleaseEvent(ctx, tx, replacedID, domain.ReleaseEventReplaced, map[string]any{"byReleaseId": releaseID}, input.CreatedByUserID); err != nil {
			return domain.ReleaseRecord{}, domain.ReleaseRoute{}, err
		}
	}
	if err := endRollouts(ctx, tx, replacedReleaseIDs...); err != nil {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, fmt.Errorf("commit create release: %w", err)
	}

	record, err := r.GetRelease(ctx, releaseID)
	if err != nil {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, err
	}
	route, err := r.GetReleaseRoute(ctx, routeID)
	if err != nil {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, err
	}
	return record, route, nil
}

func activeReleaseExistsForBuild(ctx context.Context, tx pgx.Tx, buildRecordID string, moduleID string, environment string, runtimeVersion string, channel string, routeType domain.ReleaseRouteType) (bool, error) {
	var exists bool
	err := tx.QueryRow(ctx, `
		select exists(
			select 1
			from release_routes route
			join release_records rr on rr.id = route.release_id
			where route.module_id = $1
				and route.environment_id = $2
				and route.runtime_version = $5
				and route.channel = $6
				and route.route_type = $3
				and route.status = 'active'
				and rr.status = 'active'
				and rr.build_record_id = $4
		)
	`, moduleID, environment, routeType, buildRecordID, runtimeVersion, channel).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("query existing active release route: %w", err)
	}
	return exists, nil
}

func activeReleaseRouteExists(ctx context.Context, tx pgx.Tx, moduleID string, environment string, runtimeVersion string, channel string, routeType domain.ReleaseRouteType) (bool, error) {
	var exists bool
	if err := tx.QueryRow(ctx, `
		select exists(
			select 1
			from release_routes route
			join release_records rr on rr.id = route.release_id
			where route.module_id = $1
				and route.environment_id = $2
				and route.runtime_version = $4
				and route.channel = $5
				and route.route_type = $3
				and route.status = 'active'
				and rr.status = 'active'
		)
	`, moduleID, environment, routeType, runtimeVersion, channel).Scan(&exists); err != nil {
		return false, fmt.Errorf("query active release route: %w", err)
	}
	return exists, nil
}

func releaseRouteTypeForInput(input domain.ReleaseCreateInput) domain.ReleaseRouteType {
	if input.ReleaseType == domain.ReleaseTypeGray && input.GrayStrategy == domain.ReleaseGrayStrategyPercentage {
		return domain.ReleaseRouteTypePercentage
	}
	return domain.ReleaseRouteTypeDefault
}

func (r *ReleaseRepository) GetRelease(ctx context.Context, id string) (domain.ReleaseRecord, error) {
	tenantID, err := tenantFilter(ctx)
	if err != nil {
		return domain.ReleaseRecord{}, err
	}
	return scanReleaseRecord(r.pool.QueryRow(ctx, releaseRecordSelectSQL()+`
		where rr.id = $1 and ($2::text = '' or m.tenant_id = $2)
	`, id, tenantID))
}

func (r *ReleaseRepository) GetReleaseRoute(ctx context.Context, id string) (domain.ReleaseRoute, error) {
	tenantID, err := tenantFilter(ctx)
	if err != nil {
		return domain.ReleaseRoute{}, err
	}
	return scanReleaseRoute(r.pool.QueryRow(ctx, releaseRouteSelectSQL()+`
		where route.id = $1 and ($2::text = '' or m.tenant_id = $2)
	`, id, tenantID))
}

func (r *ReleaseRepository) ListReleases(ctx context.Context, filters domain.ReleaseRecordFilters) ([]domain.ReleaseRecord, domain.ReleaseRecordSummary, error) {
	tenantID, err := tenantFilter(ctx)
	if err != nil {
		return nil, domain.ReleaseRecordSummary{}, err
	}
	summary, err := r.releaseRecordSummary(ctx, tenantID, filters)
	if err != nil {
		return nil, domain.ReleaseRecordSummary{}, err
	}

	rows, err := r.pool.Query(ctx, releaseRecordSelectSQL()+`
		where ($1 = '' or rr.module_id = $1)
			and ($2 = '' or e.code = $2)
			and ($3 = '' or rr.status = $3)
			and ($4 = '' or rr.release_type = $4)
			and ($5 = '' or m.application_id = $5)
			and ($8::text is null or rr.channel = $8)
			and ($9::text = '' or m.tenant_id = $9)
		order by rr.created_at desc, rr.id desc
		limit nullif($6, 0) offset $7
	`, filters.ModuleID, filters.Environment, string(filters.Status), string(filters.ReleaseType), filters.ApplicationID, filters.Pagination.Limit(), filters.Pagination.Offset(), filters.Channel, tenantID)
	if err != nil {
		return nil, domain.ReleaseRecordSummary{}, fmt.Errorf("query release records: %w", err)
	}
	defer rows.Close()

	records := make([]domain.ReleaseRecord, 0)
	for rows.Next() {
		record, err := scanReleaseRecord(rows)
		if err != nil {
			return nil, domain.ReleaseRecordSummary{}, err
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.ReleaseRecordSummary{}, fmt.Errorf("iterate release records: %w", err)
	}
	return records, summary, nil
}

func (r *ReleaseRepository) releaseRecordSummary(ctx context.Context, tenantID string, filters domain.ReleaseRecordFilters) (domain.ReleaseRecordSummary, error) {
	var summary domain.ReleaseRecordSummary
	if err := r.pool.QueryRow(ctx, `
		select
			count(*)::integer,
			count(*) filter (where rr.status = 'active')::integer,
			count(*) filter (where rr.status = 'inactive')::integer
		from release_records rr
		join modules m on m.id = rr.module_id
		join environments e on e.id = rr.environment_id
		where ($1 = '' or rr.module_id = $1)
			and ($2 = '' or e.code = $2)
			and ($3 = '' or rr.status = $3)
			and ($4 = '' or rr.release_type = $4)
			and ($5 = '' or m.application_id = $5)
			and ($6::text is null or rr.channel = $6)
			and ($7::text = '' or m.tenant_id = $7)
	`, filters.ModuleID, filters.Environment, string(filters.Status), string(filters.ReleaseType), filters.ApplicationID, filters.Channel, tenantID).Scan(
		&summary.Total,
		&summary.Active,
		&summary.Inactive,
	); err != nil {
		return domain.ReleaseRecordSummary{}, fmt.Errorf("summarize release records: %w", err)
	}
	return summary, nil
}

func (r *ReleaseRepository) ResolveReleaseRoute(ctx context.Context, input domain.ReleaseResolveInput) (domain.ReleaseRoute, error) {
	tenantID, err := tenantFilter(ctx)
	if err != nil {
		return domain.ReleaseRoute{}, err
	}
	route, err := scanReleaseRoute(r.pool.QueryRow(ctx, releaseRouteSelectSQL()+`
			where route.id = (
				select candidate.id
				from release_routes candidate
				join release_records rr on rr.id = candidate.release_id
				join modules cm on cm.id = candidate.module_id
				join environments ce on ce.id = candidate.environment_id
				where candidate.module_id = $1
					and ce.code = $2
					and ($6::text = '' or cm.tenant_id = $6)
					and ($4 = '' or candidate.runtime_version = $4)
					and (candidate.channel = $5 or candidate.channel = '')
					and candidate.status = 'active'
					and rr.status = 'active'
					and (
						(
							$3 <> ''
							and candidate.route_type = 'percentage'
							and rr.release_type = 'gray'
							and rr.gray_strategy = 'percentage'
							and rr.gray_percentage > 0
							and (('x' || substr(md5($3 || ':' || rr.id::text), 1, 7))::bit(28)::int % 100) < rr.gray_percentage
						)
						or candidate.route_type = 'default'
					)
				order by
					case when candidate.channel = $5 then 0 else 1 end,
					case when candidate.route_type = 'percentage' then 0 else 1 end,
					candidate.created_at desc
				limit 1
			)
		`, input.ModuleID, input.Environment, input.UserID, input.RuntimeVersion, input.Channel, tenantID))
	if err != nil {
		if errors.Is(err, domain.ErrReleaseRouteNotFound) {
			return domain.ReleaseRoute{}, r.resolveReleaseRouteMissingDependency(ctx, input)
		}
		return domain.ReleaseRoute{}, err
	}
	return route, nil
}

func (r *ReleaseRepository) UpdateReleaseGrayPercentage(ctx context.Context, input domain.ReleaseGrayPercentageUpdateInput) (domain.ReleaseRecord, domain.ReleaseRoute, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, fmt.Errorf("begin update release gray percentage: %w", err)
	}
	defer rollbackMigration(ctx, tx)

	tenantID, err := tenantFilter(ctx)
	if err != nil {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, err
	}
	var moduleID string
	var environment string
	var releaseType domain.ReleaseType
	var grayStrategy domain.ReleaseGrayStrategy
	var releaseStatus domain.ReleaseStatus
	var routeID string
	var routeStatus domain.ReleaseRouteStatus
	var runtimeVersion string
	var channel string
	var previousPercentage int
	err = tx.QueryRow(ctx, `
		select
			rr.module_id,
			rr.environment_id,
			rr.release_type,
			rr.gray_strategy,
			rr.gray_percentage,
			rr.status,
			route.id,
			route.status,
			route.runtime_version,
			route.channel
		from release_records rr
		join release_routes route on route.release_id = rr.id
			and route.route_type = 'percentage'
		join modules m on m.id = rr.module_id
		where rr.id = $1 and ($2::text = '' or m.tenant_id = $2)
		for update of rr, route
	`, input.ID, tenantID).Scan(&moduleID, &environment, &releaseType, &grayStrategy, &previousPercentage, &releaseStatus, &routeID, &routeStatus, &runtimeVersion, &channel)
	if errors.Is(err, pgx.ErrNoRows) {
		if exists, existsErr := r.releaseExists(ctx, tx, input.ID); existsErr != nil {
			return domain.ReleaseRecord{}, domain.ReleaseRoute{}, existsErr
		} else if exists {
			return domain.ReleaseRecord{}, domain.ReleaseRoute{}, domain.ErrInvalidReleaseInput
		}
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, domain.ErrReleaseNotFound
	}
	if err != nil {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, fmt.Errorf("query percentage release: %w", err)
	}
	if releaseType != domain.ReleaseTypeGray ||
		grayStrategy != domain.ReleaseGrayStrategyPercentage ||
		releaseStatus != domain.ReleaseStatusActive ||
		routeStatus != domain.ReleaseRouteStatusActive {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, domain.ErrInvalidReleaseInput
	}

	// 手动调整比例时暂停进行中的放量计划，转全量时计划结束，见 docs/release-rollouts.md 第 5 节。
	if err := pauseRolloutForManualChange(ctx, tx, input.ID, input.GrayPercentage == 100, input.UpdatedByUserID); err != nil {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, err
	}

	if input.GrayPercentage == 100 {
		replacedReleaseIDs, err := r.promotePercentageReleaseToFull(ctx, tx, input.ID, routeID, moduleID, environment, runtimeVersion, channel)
		if err != nil {
			return domain.ReleaseRecord{}, domain.ReleaseRoute{}, err
		}
		if err := insertReleaseEvent(ctx, tx, input.ID, domain.ReleaseEventPromotedToFull, map[string]any{"fromPercentage": previousPercentage}, input.UpdatedByUserID); err != nil {
			return domain.ReleaseRecord{}, domain.ReleaseRoute{}, err
		}
		for _, replacedID := range replacedReleaseIDs {
			if err := insertReleaseEvent(ctx, tx, replacedID, domain.ReleaseEventReplaced, map[string]any{"byReleaseId": input.ID}, input.UpdatedByUserID); err != nil {
				return domain.ReleaseRecord{}, domain.ReleaseRoute{}, err
			}
		}
	} else {
		if _, err := tx.Exec(ctx, `
			update release_records
			set gray_percentage = $2,
				updated_at = now()
			where id = $1
		`, input.ID, input.GrayPercentage); err != nil {
			return domain.ReleaseRecord{}, domain.ReleaseRoute{}, fmt.Errorf("update release gray percentage: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			update release_routes
			set updated_at = now()
			where id = $1
		`, routeID); err != nil {
			return domain.ReleaseRecord{}, domain.ReleaseRoute{}, fmt.Errorf("touch release percentage route: %w", err)
		}
		if err := insertReleaseEvent(ctx, tx, input.ID, domain.ReleaseEventGrayPercentageUpdated,
			map[string]any{"from": previousPercentage, "to": input.GrayPercentage}, input.UpdatedByUserID); err != nil {
			return domain.ReleaseRecord{}, domain.ReleaseRoute{}, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, fmt.Errorf("commit update release gray percentage: %w", err)
	}

	record, err := r.GetRelease(ctx, input.ID)
	if err != nil {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, err
	}
	route, err := r.GetReleaseRoute(ctx, routeID)
	if err != nil {
		return domain.ReleaseRecord{}, domain.ReleaseRoute{}, err
	}
	return record, route, nil
}

func (r *ReleaseRepository) releaseExists(ctx context.Context, tx pgx.Tx, id string) (bool, error) {
	tenantID, err := tenantFilter(ctx)
	if err != nil {
		return false, err
	}
	var exists bool
	if err := tx.QueryRow(ctx, `
		select exists(
			select 1 from release_records rr join modules m on m.id = rr.module_id
			where rr.id = $1 and ($2::text = '' or m.tenant_id = $2)
		)
	`, id, tenantID).Scan(&exists); err != nil {
		return false, fmt.Errorf("query release existence: %w", err)
	}
	return exists, nil
}

// promotePercentageReleaseToFull 把百分比灰度转为全量，只顶掉同一渠道、同一 runtime_version 下的默认路由。
func (r *ReleaseRepository) promotePercentageReleaseToFull(ctx context.Context, tx pgx.Tx, releaseID string, routeID string, moduleID string, environment string, runtimeVersion string, channel string) ([]string, error) {
	replacedReleaseIDs, err := queryReleaseIDs(ctx, tx, `
		with deactivated_routes as (
			update release_routes
			set status = 'inactive', updated_at = now()
			where module_id = $1
				and environment_id = $2
				and runtime_version = $4
				and channel = $5
				and route_type = 'default'
				and status = 'active'
			returning release_id
		)
		update release_records rr
		set status = 'inactive', updated_at = now()
		from deactivated_routes
		where rr.id = deactivated_routes.release_id
			and rr.id <> $3
		returning rr.id::text
	`, moduleID, environment, releaseID, runtimeVersion, channel)
	if err != nil {
		return nil, fmt.Errorf("deactivate previous full release route: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		update release_records
		set release_type = 'full',
			gray_strategy = '',
			gray_percentage = 0,
			expires_at = null,
			updated_at = now()
		where id = $1
	`, releaseID); err != nil {
		return nil, fmt.Errorf("promote release record to full: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		update release_routes
		set route_type = 'default',
			status = 'active',
			updated_at = now()
		where id = $1
	`, routeID); err != nil {
		if isCheckViolation(err) || isUniqueViolation(err) {
			return nil, domain.ErrInvalidReleaseInput
		}
		return nil, fmt.Errorf("promote release route to default: %w", err)
	}
	return replacedReleaseIDs, nil
}

func (r *ReleaseRepository) resolveReleaseRouteMissingDependency(ctx context.Context, input domain.ReleaseResolveInput) error {
	tenantID, err := tenantFilter(ctx)
	if err != nil {
		return err
	}
	var moduleExists bool
	if err := r.pool.QueryRow(ctx, `
		select exists(select 1 from modules where id = $1 and ($2::text = '' or tenant_id = $2))
	`, input.ModuleID, tenantID).Scan(&moduleExists); err != nil {
		return fmt.Errorf("query release route module dependency: %w", err)
	}
	if !moduleExists {
		return domain.ErrModuleNotFound
	}

	var environmentExists bool
	if err := r.pool.QueryRow(ctx, `
		select exists(
			select 1 from environments e join modules m on m.tenant_id = e.tenant_id
			where m.id = $1 and e.code = $2
		)
	`, input.ModuleID, input.Environment).Scan(&environmentExists); err != nil {
		return fmt.Errorf("query release route environment dependency: %w", err)
	}
	if !environmentExists {
		return domain.ErrEnvironmentNotFound
	}
	return domain.ErrReleaseRouteNotFound
}

func releaseRecordSelectSQL() string {
	return `
		select
			rr.id,
			a.id as application_id,
			a.name as application_name,
			rr.module_id,
			m.name as module_name,
			e.code as environment_code,
			e.name as environment_name,
			e.protected as environment_protected,
			rr.build_record_id,
			coalesce(build.number, 0),
			coalesce(build.branch, ''),
			coalesce(build.commit_sha, ''),
			coalesce(build.commit_title, ''),
			coalesce(build.commit_author_name, ''),
			build.committed_at,
			m.repository_web_url,
			route.runtime_version,
			rr.channel,
			rr.release_type,
			rr.gray_strategy,
			rr.gray_percentage,
			rr.update_mode,
			rr.expires_at,
			rr.status,
			coalesce(health.status, ''),
			rr.artifact_key,
			rr.artifact_url,
			rr.description,
			rr.created_by_user_id,
			u.name as created_by,
			rr.created_at,
			rr.updated_at,
			rollout.release_id is not null,
			coalesce(rollout.steps, '{}'),
			coalesce(rollout.interval_minutes, 0),
			coalesce(rollout.current_step, 0),
			coalesce(rollout.status, ''),
			coalesce(rollout.reason, ''),
			rollout.next_step_at,
			rollout.created_at,
			rollout.updated_at
		from release_records rr
		join modules m on m.id = rr.module_id
		join applications a on a.id = m.application_id
		join environments e on e.id = rr.environment_id
		join users u on u.id = rr.created_by_user_id
		join release_routes route on route.release_id = rr.id
		left join release_health health on health.release_id = rr.id
		left join build_records build on build.id = rr.build_record_id
		left join release_rollouts rollout on rollout.release_id = rr.id
	`
}

func releaseRouteSelectSQL() string {
	return `
		select
			route.id,
			a.name as application_name,
			route.module_id,
			m.name as module_name,
			e.code as environment_code,
			e.name as environment_name,
			route.release_id,
			rr.build_record_id,
			route.runtime_version,
			route.channel,
			route.route_type,
			rr.gray_strategy,
			rr.gray_percentage,
			route.status,
			rr.artifact_key,
			rr.artifact_url,
			route.created_by_user_id,
			u.name as created_by,
			route.created_at,
			route.updated_at
		from release_routes route
		join release_records rr on rr.id = route.release_id
		join modules m on m.id = route.module_id
		join applications a on a.id = m.application_id
		join environments e on e.id = route.environment_id
		join users u on u.id = route.created_by_user_id
	`
}

func scanReleaseRecord(row releaseRecordRow) (domain.ReleaseRecord, error) {
	var record domain.ReleaseRecord
	var expiresAt, committedAt sql.NullTime
	var hasRollout bool
	var rollout domain.ReleaseRollout
	var rolloutNextStepAt, rolloutCreatedAt, rolloutUpdatedAt sql.NullTime
	if err := row.Scan(
		&record.ID,
		&record.ApplicationID,
		&record.ApplicationName,
		&record.ModuleID,
		&record.ModuleName,
		&record.Environment,
		&record.EnvironmentName,
		&record.EnvironmentProtected,
		&record.BuildRecordID,
		&record.Build.Number,
		&record.Build.Branch,
		&record.Build.CommitSHA,
		&record.Build.CommitTitle,
		&record.Build.CommitAuthorName,
		&committedAt,
		&record.Build.RepositoryWebURL,
		&record.RuntimeVersion,
		&record.Channel,
		&record.ReleaseType,
		&record.GrayStrategy,
		&record.GrayPercentage,
		&record.UpdateMode,
		&expiresAt,
		&record.Status,
		&record.HealthStatus,
		&record.ArtifactKey,
		&record.ArtifactURL,
		&record.Description,
		&record.CreatedByUserID,
		&record.CreatedBy,
		&record.CreatedAt,
		&record.UpdatedAt,
		&hasRollout,
		&rollout.Steps,
		&rollout.IntervalMinutes,
		&rollout.CurrentStep,
		&rollout.Status,
		&rollout.Reason,
		&rolloutNextStepAt,
		&rolloutCreatedAt,
		&rolloutUpdatedAt,
	); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ReleaseRecord{}, domain.ErrReleaseNotFound
		}
		return domain.ReleaseRecord{}, fmt.Errorf("scan release record: %w", err)
	}
	if hasRollout {
		rollout.ReleaseID = record.ID
		rollout.NextStepAt, rollout.CreatedAt, rollout.UpdatedAt = rolloutNextStepAt.Time, rolloutCreatedAt.Time, rolloutUpdatedAt.Time
		record.Rollout = &rollout
	}
	if expiresAt.Valid {
		record.ExpiresAt = &expiresAt.Time
	}
	if committedAt.Valid {
		record.Build.CommittedAt = &committedAt.Time
	}
	return record, nil
}

func scanReleaseRoute(row releaseRecordRow) (domain.ReleaseRoute, error) {
	var route domain.ReleaseRoute
	if err := row.Scan(
		&route.ID,
		&route.ApplicationName,
		&route.ModuleID,
		&route.ModuleName,
		&route.Environment,
		&route.EnvironmentName,
		&route.ReleaseID,
		&route.BuildRecordID,
		&route.RuntimeVersion,
		&route.Channel,
		&route.RouteType,
		&route.GrayStrategy,
		&route.GrayPercentage,
		&route.Status,
		&route.ArtifactKey,
		&route.ArtifactURL,
		&route.CreatedByUserID,
		&route.CreatedBy,
		&route.CreatedAt,
		&route.UpdatedAt,
	); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ReleaseRoute{}, domain.ErrReleaseRouteNotFound
		}
		return domain.ReleaseRoute{}, fmt.Errorf("scan release route: %w", err)
	}
	return route, nil
}

func newReleaseID() string {
	return uuid.NewString()
}

func newReleaseRouteID() string {
	return uuid.NewString()
}
