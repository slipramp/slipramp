package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/artifact"
	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/objectstore"
	"github.com/slipramp/slipramp/internal/repository"
	"github.com/slipramp/slipramp/internal/run"
	"github.com/slipramp/slipramp/internal/runreport"
	"github.com/slipramp/slipramp/internal/runreport/ansible"
	"github.com/slipramp/slipramp/internal/runreport/infrastructure"
	"github.com/slipramp/slipramp/internal/runreport/model"
	"github.com/slipramp/slipramp/internal/runreport/pyinfra"
	"github.com/slipramp/slipramp/internal/runreport/steps"
)

func TestArtifactTransferIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	objects := integrationArtifactObjects(t, ctx)

	createdAt := time.Date(2026, time.October, 17, 12, 0, 0, 0, time.UTC)
	runID := createArtifactTestRun(t, ctx, database, createdAt)
	service := artifact.NewService(artifact.Dependencies{
		Runs:      database,
		Artifacts: database,
		LogChunks: database,
		Contents:  objects,
		TokenKey:  []byte("integration-artifact-token-key-32-bytes"),
	})

	contents := []byte("durable plan contents")
	digest := sha256.Sum256(contents)
	encodedDigest := hex.EncodeToString(digest[:])
	upload := artifact.UploadRequest{
		ExecutionID: runID,
		Name:        "plan",
		Body:        bytes.NewReader(contents),
		SizeBytes:   int64(len(contents)),
		SHA256:      encodedDigest,
	}
	if err := service.Upload(ctx, upload); err != nil {
		t.Fatalf("Upload() error = %v", err)
	}
	upload.Body = bytes.NewReader(contents)
	if err := service.Upload(ctx, upload); err != nil {
		t.Fatalf("idempotent Upload() error = %v", err)
	}

	records, err := service.List(ctx, runID)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(records) != 1 || records[0].Name != "plan" ||
		records[0].SHA256 == nil || *records[0].SHA256 != encodedDigest {
		t.Fatalf("List() = %#v", records)
	}

	content, err := service.OpenArtifact(ctx, records[0].ID)
	if err != nil {
		t.Fatalf("OpenArtifact() error = %v", err)
	}
	downloaded, readErr := io.ReadAll(content.Body)
	closeErr := content.Body.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		t.Fatalf("read artifact contents: %v", err)
	}
	if !bytes.Equal(downloaded, contents) {
		t.Fatalf("downloaded contents = %q, want %q", downloaded, contents)
	}

	conflict := upload
	conflict.Body = strings.NewReader("other")
	conflict.SizeBytes = 5
	otherDigest := sha256.Sum256([]byte("other"))
	conflict.SHA256 = hex.EncodeToString(otherDigest[:])
	if err := service.Upload(ctx, conflict); !errors.Is(err, artifact.ErrChunkConflict) {
		t.Fatalf("conflicting Upload() error = %v, want chunk conflict", err)
	}

	reportSource := []byte(`{
		"format_version":"1.0",
		"terraform_version":"1.14.3",
		"applyable":true,
		"resource_changes":[{
			"address":"example.main",
			"mode":"managed",
			"type":"example",
			"name":"main",
			"provider_name":"registry.example.com/example/provider",
			"change":{"actions":["create"]}
		}]
	}`)
	reportDigest := sha256.Sum256(reportSource)
	reportUpload := artifact.UploadRequest{
		ExecutionID: runID,
		Name:        "plan-report",
		Body:        bytes.NewReader(reportSource),
		SizeBytes:   int64(len(reportSource)),
		SHA256:      hex.EncodeToString(reportDigest[:]),
	}
	if err := service.Upload(ctx, reportUpload); err != nil {
		t.Fatalf("Upload(report) error = %v", err)
	}

	records, err = service.List(ctx, runID)
	if err != nil {
		t.Fatalf("List() after report error = %v", err)
	}
	var reportRecord *artifact.Record
	for index := range records {
		if records[index].Name == "plan-report" {
			reportRecord = &records[index]
		}
	}
	if reportRecord == nil || reportRecord.Report == nil {
		t.Fatalf("report Artifact was not listed: %#v", records)
	}
	reportSummary, ok := reportRecord.Report.Summary.(*infrastructure.InfrastructurePlanSummary)
	if !ok || reportSummary.ResourceChanges.Create != 1 {
		t.Fatalf("stored report summary = %#v", reportRecord.Report.Summary)
	}
	reportContent, err := service.OpenReport(ctx, reportRecord.ID)
	if err != nil {
		t.Fatalf("OpenReport() error = %v", err)
	}
	plan, ok := reportContent.Report.(*infrastructure.InfrastructurePlanReport)
	if !ok || len(plan.ResourceChanges) != 1 || plan.ResourceChanges[0].Address != "example.main" {
		t.Fatalf("OpenReport() report = %#v", reportContent.Report)
	}

	logContents := []byte("first line\nsecond line\n")
	var offset int64
	for line := range bytes.Lines(logContents) {
		if err := service.AppendLogChunk(ctx, artifact.AppendLogChunkRequest{
			ExecutionID: runID,
			ClusterName: "colo",
			OffsetBytes: offset,
			Contents:    line,
		}); err != nil {
			t.Fatalf("AppendLogChunk(%d) error = %v", offset, err)
		}
		offset += int64(len(line))
	}
	logDigest := sha256.Sum256(logContents)
	encodedLogDigest := hex.EncodeToString(logDigest[:])
	if err := service.SealLog(ctx, artifact.SealLogRequest{
		ExecutionID: runID,
		ClusterName: "colo",
		SizeBytes:   int64(len(logContents)),
		SHA256:      encodedLogDigest,
	}); err != nil {
		t.Fatalf("SealLog() error = %v", err)
	}

	records, err = service.List(ctx, runID)
	if err != nil {
		t.Fatalf("List() after log seal error = %v", err)
	}
	var logID uuid.UUID
	for _, record := range records {
		if record.Kind == artifact.KindLog {
			logID = record.ID
		}
	}
	if logID == uuid.Nil {
		t.Fatal("sealed log was not listed")
	}
	logContent, err := service.OpenArtifact(ctx, logID)
	if err != nil {
		t.Fatalf("OpenArtifact(log) error = %v", err)
	}
	downloadedLog, readErr := io.ReadAll(logContent.Body)
	closeErr = logContent.Body.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		t.Fatalf("read log contents: %v", err)
	}
	if !bytes.Equal(downloadedLog, logContents) {
		t.Fatalf("downloaded log = %q, want %q", downloadedLog, logContents)
	}

	for _, record := range records {
		if record.Report != nil {
			key := record.Report.ProjectionObjectKey
			t.Cleanup(func() {
				if err := objects.Delete(context.Background(), key); err != nil {
					t.Errorf("delete test report projection %q: %v", key, err)
				}
			})
		}
		if record.ObjectKey != nil {
			key := *record.ObjectKey
			t.Cleanup(func() {
				if err := objects.Delete(context.Background(), key); err != nil {
					t.Errorf("delete test artifact %q: %v", key, err)
				}
			})
		}
		if record.Kind != artifact.KindLog {
			continue
		}
		chunks, err := database.ListLogChunks(ctx, record.ID, 0)
		if err != nil {
			t.Fatalf("list log chunks for cleanup: %v", err)
		}
		for _, chunk := range chunks {
			key := chunk.ObjectKey
			t.Cleanup(func() {
				if err := objects.Delete(context.Background(), key); err != nil {
					t.Errorf("delete test log chunk %q: %v", key, err)
				}
			})
		}
	}
}

func TestArtifactReportPersistenceIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	createdAt := time.Date(2026, time.October, 29, 12, 0, 0, 0, time.UTC)
	runID := createArtifactTestRun(t, ctx, database, createdAt)
	digest := strings.Repeat("a", 64)
	objectKey := "runs/report/artifacts/plan-report/content-a"
	sealedAt := createdAt.Add(time.Minute)
	record := artifact.Artifact{
		ID:             uuid.New(),
		RunID:          runID,
		Name:           "plan-report",
		Kind:           artifact.KindOutput,
		State:          artifact.StateSealed,
		MediaType:      infrastructure.TerraformPlanMediaType,
		SizeBytes:      512,
		SHA256:         &digest,
		Sensitive:      true,
		ObjectKey:      &objectKey,
		RetentionState: artifact.RetentionRetained,
		CreatedAt:      sealedAt,
		SealedAt:       &sealedAt,
	}
	report := testArtifactReport(
		t,
		record.ID,
		"runs/report/artifacts/plan-report/reports/terraform-plan-v1-a.json",
		sealedAt,
	)
	created, err := database.CreateArtifactWithReport(ctx, record, report)
	if err != nil {
		t.Fatalf("CreateArtifactWithReport() error = %v", err)
	}
	if created.ID != record.ID || created.SHA256 == nil || *created.SHA256 != digest ||
		created.ObjectKey == nil || *created.ObjectKey != objectKey {
		t.Fatalf("CreateArtifactWithReport() = %#v, want %#v", created, record)
	}

	loaded, err := database.GetArtifactReport(ctx, record.ID)
	if err != nil {
		t.Fatalf("GetArtifactReport() error = %v", err)
	}
	summary, ok := loaded.Summary.(*infrastructure.InfrastructurePlanSummary)
	if !ok || summary.ResourceChanges.Create != 1 ||
		loaded.ProjectionObjectKey != report.ProjectionObjectKey || loaded.ProjectionSHA256 != report.ProjectionSHA256 {
		t.Errorf("GetArtifactReport() = %#v", loaded)
	}
	reports, err := database.ListArtifactReportsForRun(ctx, runID)
	if err != nil || len(reports) != 1 || reports[0].ArtifactID != record.ID {
		t.Fatalf("ListArtifactReportsForRun() = %#v, error = %v", reports, err)
	}
	usage, err := database.GetArtifactStorageUsage(ctx)
	if err != nil {
		t.Fatalf("GetArtifactStorageUsage() error = %v", err)
	}
	wantUsage := artifact.StorageUsage{
		ArtifactCount: 1,
		RecordedBytes: record.SizeBytes + report.ProjectionSizeBytes,
	}
	if usage != wantUsage {
		t.Errorf("GetArtifactStorageUsage() = %#v, want %#v", usage, wantUsage)
	}

	conflict := record
	conflict.ID = uuid.New()
	conflict.Name = "conflicting-report"
	conflictObjectKey := "runs/report/artifacts/conflicting-report/content-b"
	conflict.ObjectKey = &conflictObjectKey
	conflictingReport := testArtifactReport(t, conflict.ID, report.ProjectionObjectKey, sealedAt)
	if _, err := database.CreateArtifactWithReport(ctx, conflict, conflictingReport); !errors.Is(err, artifact.ErrAlreadyExists) {
		t.Fatalf("CreateArtifactWithReport(conflict) error = %v, want already exists", err)
	}
	if _, err := database.GetArtifact(ctx, conflict.ID); !errors.Is(err, artifact.ErrNotFound) {
		t.Fatalf("rolled-back Artifact lookup error = %v, want not found", err)
	}
}

func TestOpenTofuArtifactReportPersistenceIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	createdAt := time.Date(2026, time.October, 30, 15, 0, 0, 0, time.UTC)
	runID := createArtifactTestRun(t, ctx, database, createdAt)
	report, err := infrastructure.DecodeOpenTofuPlan(strings.NewReader(`{
		"format_version":"1.2",
		"terraform_version":"1.13.2",
		"errored":false,
		"resource_changes":[{
			"address":"terraform_data.forgotten",
			"mode":"managed",
			"type":"terraform_data",
			"name":"forgotten",
			"provider_name":"terraform.io/builtin/terraform",
			"change":{"actions":["forget"]}
		}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	projection, err := model.Encode(report)
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("c", 64)
	objectKey := "runs/report/artifacts/opentofu-plan-report/content-a"
	record := artifact.Artifact{
		ID:             uuid.New(),
		RunID:          runID,
		Name:           "opentofu-plan-report",
		Kind:           artifact.KindOutput,
		State:          artifact.StateSealed,
		MediaType:      infrastructure.OpenTofuPlanMediaType,
		SizeBytes:      512,
		SHA256:         &digest,
		Sensitive:      true,
		ObjectKey:      &objectKey,
		RetentionState: artifact.RetentionRetained,
		CreatedAt:      createdAt,
		SealedAt:       &createdAt,
	}
	metadata, err := runreport.NewArtifactReport(
		record.ID,
		report,
		"runs/report/artifacts/opentofu-plan-report/reports/opentofu-plan-v1-a.json",
		projection,
		createdAt,
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.CreateArtifactWithReport(ctx, record, metadata); err != nil {
		t.Fatalf("CreateArtifactWithReport() error = %v", err)
	}

	loaded, err := database.GetArtifactReport(ctx, record.ID)
	if err != nil {
		t.Fatalf("GetArtifactReport() error = %v", err)
	}
	summary, ok := loaded.Summary.(*infrastructure.InfrastructurePlanSummary)
	if !ok || loaded.Kind != infrastructure.OpenTofuPlanKind || loaded.Tool != "opentofu" ||
		summary.ResourceChanges.Forget != 1 {
		t.Errorf("GetArtifactReport() = %#v", loaded)
	}
}

func TestPyinfraArtifactReportPersistenceIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	createdAt := time.Date(2026, time.October, 29, 16, 0, 0, 0, time.UTC)
	runID := createArtifactTestRun(t, ctx, database, createdAt)
	report, err := pyinfra.DecodePyinfraDeploy(strings.NewReader(`{
		"plan":[{
			"op_hash":"package",
			"names":["server.package"],
			"hosts_with_change":["web-1"],
			"hosts_with_conditional_change":[]
		}],
		"results":{
			"operations":[{
				"op_hash":"package",
				"hosts":1,
				"success":["web-1"],
				"error":[],
				"no_change":[]
			}],
			"totals":{"hosts":1,"success":1,"error":0,"no_change":0},
			"failed_hosts":[]
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	projection, err := model.Encode(report)
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("b", 64)
	objectKey := "runs/report/artifacts/deploy-report/content-a"
	record := artifact.Artifact{
		ID:             uuid.New(),
		RunID:          runID,
		Name:           "deploy-report",
		Kind:           artifact.KindOutput,
		State:          artifact.StateSealed,
		MediaType:      pyinfra.DeployMediaType,
		SizeBytes:      512,
		SHA256:         &digest,
		Sensitive:      true,
		ObjectKey:      &objectKey,
		RetentionState: artifact.RetentionRetained,
		CreatedAt:      createdAt,
		SealedAt:       &createdAt,
	}
	metadata, err := runreport.NewArtifactReport(
		record.ID,
		report,
		"runs/report/artifacts/deploy-report/reports/pyinfra-deploy-v1-a.json",
		projection,
		createdAt,
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.CreateArtifactWithReport(ctx, record, metadata); err != nil {
		t.Fatalf("CreateArtifactWithReport() error = %v", err)
	}

	loaded, err := database.GetArtifactReport(ctx, record.ID)
	if err != nil {
		t.Fatalf("GetArtifactReport() error = %v", err)
	}
	summary, ok := loaded.Summary.(*pyinfra.PyinfraDeploySummary)
	if !ok || loaded.Kind != pyinfra.DeployKind || loaded.Mode != model.ApplyMode ||
		summary.Results == nil || summary.Results.ChangedHostOperations != 1 {
		t.Errorf("GetArtifactReport() = %#v", loaded)
	}
}

func TestAnsibleArtifactReportPersistenceIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	createdAt := time.Date(2026, time.November, 2, 16, 0, 0, 0, time.UTC)
	runID := createArtifactTestRun(t, ctx, database, createdAt)
	envelope := model.Envelope{
		Kind:           ansible.PlaybookKind,
		SchemaVersion:  ansible.SchemaVersion,
		AdapterVersion: ansible.AdapterVersion,
		Tool:           "ansible",
		ToolVersion:    "2.21.5",
		Mode:           model.ApplyMode,
	}
	report := ansible.AnsiblePlaybookReport{
		Envelope: envelope,
		Runner: ansible.AnsibleRunnerSummary{
			Version:  "2.4.3",
			Status:   ansible.AnsibleRunnerStatusSuccessful,
			ExitCode: 0,
		},
		Summary: ansible.AnsiblePlaybookSummary{
			Complete: true,
			Hosts:    1,
			Plays:    1,
			Tasks:    1,
			Results:  ansible.AnsibleOutcomeCounts{Total: 1, OK: 1},
			HostTotals: []ansible.AnsibleHostTotals{{
				Host: "web-1",
				OK:   1,
			}},
		},
		Plays: []ansible.AnsiblePlay{{
			Order: 1,
			ID:    "play",
			Name:  "Configure web host",
			Tasks: []ansible.AnsibleTask{{
				Order:  2,
				ID:     "task",
				Name:   "Install package",
				Action: "package",
				Results: []ansible.AnsibleTaskResult{{
					Order:   3,
					Host:    "web-1",
					Outcome: ansible.AnsibleOutcomeOK,
				}},
			}},
		}},
	}
	projection, err := model.Encode(report)
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("c", 64)
	objectKey := "runs/report/artifacts/ansible-report/content-a"
	record := artifact.Artifact{
		ID:             uuid.New(),
		RunID:          runID,
		Name:           "ansible-report",
		Kind:           artifact.KindOutput,
		State:          artifact.StateSealed,
		MediaType:      ansible.PlaybookMediaType,
		SizeBytes:      1024,
		SHA256:         &digest,
		Sensitive:      true,
		ObjectKey:      &objectKey,
		RetentionState: artifact.RetentionRetained,
		CreatedAt:      createdAt,
		SealedAt:       &createdAt,
	}
	metadata, err := runreport.NewArtifactReport(
		record.ID,
		report,
		"runs/report/artifacts/ansible-report/reports/ansible-playbook-v1-a.json",
		projection,
		createdAt,
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.CreateArtifactWithReport(ctx, record, metadata); err != nil {
		t.Fatalf("CreateArtifactWithReport() error = %v", err)
	}

	loaded, err := database.GetArtifactReport(ctx, record.ID)
	if err != nil {
		t.Fatalf("GetArtifactReport() error = %v", err)
	}
	summary, ok := loaded.Summary.(*ansible.AnsiblePlaybookSummary)
	if !ok || loaded.Kind != ansible.PlaybookKind || loaded.Mode != model.ApplyMode ||
		!summary.Complete || summary.Results.OK != 1 || summary.HostTotals[0].Host != "web-1" {
		t.Errorf("GetArtifactReport() = %#v", loaded)
	}
}

func TestStepArtifactReportPersistenceIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	createdAt := time.Date(2026, time.November, 14, 5, 0, 0, 0, time.UTC)
	runID := createArtifactTestRun(t, ctx, database, createdAt)
	report, err := steps.DecodeStepReport(strings.NewReader(`{
		"schemaVersion":1,
		"tool":"upgrade_k8s.py",
		"mode":"preview",
		"outcome":"succeeded",
		"durationMs":1400,
		"steps":[{
			"id":"preflight",
			"name":"Preflight",
			"outcome":"succeeded",
			"durationMs":1400
		}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	projection, err := model.Encode(report)
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("d", 64)
	objectKey := "runs/report/artifacts/step-report/content-a"
	record := artifact.Artifact{
		ID:             uuid.New(),
		RunID:          runID,
		Name:           "step-report",
		Kind:           artifact.KindOutput,
		State:          artifact.StateSealed,
		MediaType:      steps.ReportMediaType,
		SizeBytes:      256,
		SHA256:         &digest,
		Sensitive:      true,
		ObjectKey:      &objectKey,
		RetentionState: artifact.RetentionRetained,
		CreatedAt:      createdAt,
		SealedAt:       &createdAt,
	}
	metadata, err := runreport.NewArtifactReport(
		record.ID,
		report,
		"runs/report/artifacts/step-report/reports/step-report-v1-a.json",
		projection,
		createdAt,
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.CreateArtifactWithReport(ctx, record, metadata); err != nil {
		t.Fatalf("CreateArtifactWithReport() error = %v", err)
	}

	loaded, err := database.GetArtifactReport(ctx, record.ID)
	if err != nil {
		t.Fatalf("GetArtifactReport() error = %v", err)
	}
	summary, ok := loaded.Summary.(*steps.StepReportSummary)
	if !ok || loaded.Kind != steps.ReportKind || loaded.Mode != model.PreviewMode ||
		summary.Outcome != steps.OutcomeSucceeded || summary.Steps.Succeeded != 1 {
		t.Errorf("GetArtifactReport() = %#v", loaded)
	}
}

func TestArtifactPersistenceIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	createdAt := time.Date(2026, time.October, 17, 12, 0, 0, 0, time.UTC)
	runID := createArtifactTestRun(t, ctx, database, createdAt)
	execution, err := database.GetArtifactExecution(ctx, runID)
	if err != nil {
		t.Fatalf("GetArtifactExecution() error = %v", err)
	}
	if execution.ClusterName != "colo" {
		t.Errorf("Run cluster name = %q, want colo", execution.ClusterName)
	}

	artifactID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1403")
	record := artifact.Artifact{
		ID:             artifactID,
		RunID:          runID,
		ExecutionKind:  "command",
		Name:           "log",
		Kind:           artifact.KindLog,
		State:          artifact.StateOpen,
		MediaType:      "text/plain; charset=utf-8",
		RetentionState: artifact.RetentionRetained,
		CreatedAt:      createdAt.Add(time.Minute),
	}

	created, err := database.CreateArtifact(ctx, record)
	if err != nil {
		t.Fatalf("CreateArtifact() error = %v", err)
	}
	if !reflect.DeepEqual(created, record) {
		t.Errorf("CreateArtifact() = %#v, want %#v", created, record)
	}

	loaded, err := database.GetArtifact(ctx, artifactID)
	if err != nil {
		t.Fatalf("GetArtifact() error = %v", err)
	}
	if !reflect.DeepEqual(loaded, record) {
		t.Errorf("GetArtifact() = %#v, want %#v", loaded, record)
	}

	loaded, err = database.GetArtifactByRunAndName(ctx, runID, "log")
	if err != nil {
		t.Fatalf("GetArtifactByRunAndName() error = %v", err)
	}
	if loaded.ID != artifactID {
		t.Errorf("GetArtifactByRunAndName() ID = %s, want %s", loaded.ID, artifactID)
	}

	duplicate := record
	duplicate.ID = uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1404")
	if _, err := database.CreateArtifact(ctx, duplicate); !errors.Is(err, artifact.ErrAlreadyExists) {
		t.Errorf("duplicate CreateArtifact() error = %v, want already exists", err)
	}

	objectKey := "runs/018f90ff/artifacts/plan"
	outputDigest := strings.Repeat("e", 64)
	outputSealedAt := createdAt.Add(2 * time.Minute)
	output := artifact.Artifact{
		ID:             uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1405"),
		RunID:          runID,
		Name:           "plan",
		Kind:           artifact.KindOutput,
		State:          artifact.StateSealed,
		MediaType:      "application/octet-stream",
		Sensitive:      true,
		SizeBytes:      128,
		SHA256:         &outputDigest,
		ObjectKey:      &objectKey,
		RetentionState: artifact.RetentionRetained,
		CreatedAt:      outputSealedAt,
		SealedAt:       &outputSealedAt,
	}
	if _, err := database.CreateArtifact(ctx, output); err != nil {
		t.Fatalf("create output Artifact: %v", err)
	}

	artifacts, err := database.ListArtifactsForRun(ctx, runID)
	if err != nil {
		t.Fatalf("ListArtifactsForRun() error = %v", err)
	}
	if len(artifacts) != 2 || artifacts[0].ID != artifactID ||
		artifacts[1].ID != output.ID {
		t.Errorf("ListArtifactsForRun() = %#v", artifacts)
	}

	candidate, err := database.GetArtifactInputCandidate(ctx, output.ID)
	if err != nil {
		t.Fatalf("GetArtifactInputCandidate() error = %v", err)
	}
	if candidate.TargetRelevanceCommitSHA == nil ||
		*candidate.TargetRelevanceCommitSHA != "0123456789abcdef0123456789abcdef01234567" {
		t.Errorf("artifact producer relevance marker = %v", candidate.TargetRelevanceCommitSHA)
	}
	consumerID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1406")
	_, err = database.CreateRun(ctx, run.Run{
		ID: consumerID, Phase: run.PhaseQueued, Review: run.Review{State: run.ReviewStateNotRequired},
		TargetID:     candidate.TargetID,
		RepositoryID: candidate.RepositoryID, CatalogRevisionID: candidate.CatalogRevisionID,
		CommitSHA: candidate.CommitSHA, TargetName: candidate.TargetName, ActionName: "apply",
		TargetRelevanceCommitSHA: candidate.TargetRelevanceCommitSHA,
		Parameters:               map[string]any{}, PlacementName: "infrastructure", ClusterName: "colo",
		Source: run.Source{Type: run.SourceTypeAPI}, RequestDigest: strings.Repeat("f", 64),
		Snapshot: run.Snapshot{
			Action: catalog.EffectiveAction{Name: "apply", Intent: "reconcile"},
			Inputs: map[string]run.ArtifactInput{"plan": candidate},
		},
		CreatedAt: createdAt.Add(3 * time.Minute),
	}, nil)
	if err != nil {
		t.Fatalf("create artifact-consuming Run: %v", err)
	}
	bound, err := database.GetExecutionInputArtifact(ctx, consumerID, "plan")
	if err != nil || bound.ID != output.ID {
		t.Fatalf("GetExecutionInputArtifact() = %#v, error = %v", bound, err)
	}
	consumers, err := database.ListRuns(
		ctx,
		run.RunListFilter{InputArtifactID: &output.ID, Limit: 10},
	)
	if err != nil {
		t.Fatalf("ListRuns() by input Artifact error = %v", err)
	}
	if len(consumers.Items) != 1 || consumers.Items[0].ID != consumerID || consumers.Total != 1 {
		t.Errorf("ListRuns() by input Artifact = %#v, want consuming Run", consumers)
	}

	later := artifact.LogChunk{
		ArtifactID:  artifactID,
		OffsetBytes: 5,
		SizeBytes:   6,
		SHA256:      strings.Repeat("b", 64),
		ObjectKey:   "runs/018f90ff/artifacts/log/chunks/5-b",
		CreatedAt:   createdAt.Add(4 * time.Minute),
	}
	first := artifact.LogChunk{
		ArtifactID:  artifactID,
		OffsetBytes: 0,
		SizeBytes:   5,
		SHA256:      strings.Repeat("a", 64),
		ObjectKey:   "runs/018f90ff/artifacts/log/chunks/0-a",
		CreatedAt:   createdAt.Add(3 * time.Minute),
	}
	if _, err := database.CreateLogChunk(ctx, later); !errors.Is(err, artifact.ErrChunkConflict) {
		t.Errorf("gapped CreateLogChunk() error = %v, want conflict", err)
	}
	for _, chunk := range []artifact.LogChunk{first, later} {
		createdChunk, err := database.CreateLogChunk(ctx, chunk)
		if err != nil {
			t.Fatalf("CreateLogChunk(%d) error = %v", chunk.OffsetBytes, err)
		}
		if createdChunk != chunk {
			t.Errorf("CreateLogChunk(%d) = %#v, want %#v", chunk.OffsetBytes, createdChunk, chunk)
		}
	}

	if _, err := database.CreateLogChunk(ctx, first); !errors.Is(err, artifact.ErrAlreadyExists) {
		t.Errorf("duplicate CreateLogChunk() error = %v, want already exists", err)
	}
	wrongArtifact := first
	wrongArtifact.ArtifactID = output.ID
	wrongArtifact.ObjectKey = "runs/018f90ff/artifacts/plan/chunks/0-a"
	if _, err := database.CreateLogChunk(ctx, wrongArtifact); !errors.Is(err, artifact.ErrNotFound) {
		t.Errorf("output CreateLogChunk() error = %v, want not found", err)
	}

	loadedChunk, err := database.GetLogChunk(ctx, artifactID, first.OffsetBytes)
	if err != nil {
		t.Fatalf("GetLogChunk() error = %v", err)
	}
	if loadedChunk != first {
		t.Errorf("GetLogChunk() = %#v, want %#v", loadedChunk, first)
	}

	for _, test := range []struct {
		cursor int64
		want   []artifact.LogChunk
	}{
		{0, []artifact.LogChunk{first, later}},
		{first.EndOffset() - 1, []artifact.LogChunk{first, later}},
		{later.OffsetBytes, []artifact.LogChunk{later}},
		{later.EndOffset() - 1, []artifact.LogChunk{later}},
		{later.EndOffset(), nil},
		{later.EndOffset() + 1, nil},
	} {
		chunks, err := database.ListLogChunks(ctx, artifactID, test.cursor)
		if err != nil || !slices.Equal(chunks, test.want) {
			t.Errorf("ListLogChunks(%d) = %#v, error %v, want %#v", test.cursor, chunks, err, test.want)
		}
	}

	sealedAt := createdAt.Add(5 * time.Minute)
	sealed, err := database.SealArtifact(ctx, artifactID, 11, strings.Repeat("d", 64), sealedAt)
	if err != nil {
		t.Fatalf("SealArtifact() error = %v", err)
	}
	if sealed.State != artifact.StateSealed || sealed.SizeBytes != 11 ||
		sealed.SHA256 == nil || *sealed.SHA256 != strings.Repeat("d", 64) {
		t.Errorf("sealed artifact = %#v", sealed)
	}
}

func TestArtifactStorageUsagePersistenceIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	usage, err := database.GetArtifactStorageUsage(ctx)
	if err != nil {
		t.Fatalf("GetArtifactStorageUsage() empty error = %v", err)
	}
	if usage != (artifact.StorageUsage{}) {
		t.Fatalf("GetArtifactStorageUsage() empty = %#v", usage)
	}

	createdAt := time.Date(2026, time.October, 28, 12, 0, 0, 0, time.UTC)
	runID := createArtifactTestRun(t, ctx, database, createdAt)
	digest := strings.Repeat("a", 64)
	sealedAt := createdAt.Add(time.Minute)
	records := []artifact.Artifact{
		{
			ID: uuid.New(), RunID: runID, Name: "live-log", Kind: artifact.KindLog,
			State: artifact.StateOpen, MediaType: "text/plain", SizeBytes: 25,
			RetentionState: artifact.RetentionRetained, CreatedAt: createdAt,
		},
		{
			ID: uuid.New(), RunID: runID, Name: "plan", Kind: artifact.KindOutput,
			State: artifact.StateSealed, MediaType: "application/octet-stream", SizeBytes: 128,
			SHA256: &digest, RetentionState: artifact.RetentionRetained,
			CreatedAt: createdAt, SealedAt: &sealedAt,
		},
		{
			ID: uuid.New(), RunID: runID, Name: "partial-log", Kind: artifact.KindLog,
			State: artifact.StateFailed, MediaType: "text/plain", SizeBytes: 32,
			RetentionState: artifact.RetentionExpired, CreatedAt: createdAt,
		},
		{
			ID: uuid.New(), RunID: runID, Name: "deleted-plan", Kind: artifact.KindOutput,
			State: artifact.StateSealed, MediaType: "application/octet-stream", SizeBytes: 512,
			SHA256: &digest, RetentionState: artifact.RetentionDeleted,
			CreatedAt: createdAt, SealedAt: &sealedAt,
		},
	}
	for _, record := range records {
		if _, err := database.CreateArtifact(ctx, record); err != nil {
			t.Fatalf("CreateArtifact(%q) error = %v", record.Name, err)
		}
	}

	usage, err = database.GetArtifactStorageUsage(ctx)
	if err != nil {
		t.Fatalf("GetArtifactStorageUsage() error = %v", err)
	}
	want := artifact.StorageUsage{ArtifactCount: 3, RecordedBytes: 185}
	if usage != want {
		t.Errorf("GetArtifactStorageUsage() = %#v, want %#v", usage, want)
	}
}

func TestArtifactFailurePersistenceIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	createdAt := time.Date(2026, time.October, 17, 12, 0, 0, 0, time.UTC)
	runID := createArtifactTestRun(t, ctx, database, createdAt)
	record := artifact.Artifact{
		ID:             uuid.New(),
		RunID:          runID,
		Name:           "log",
		Kind:           artifact.KindLog,
		State:          artifact.StateOpen,
		MediaType:      "text/plain; charset=utf-8",
		SizeBytes:      21,
		RetentionState: artifact.RetentionRetained,
		CreatedAt:      createdAt.Add(time.Minute),
	}
	if _, err := database.CreateArtifact(ctx, record); err != nil {
		t.Fatalf("CreateArtifact() error = %v", err)
	}

	failed, err := database.FailArtifact(ctx, record.ID)
	if err != nil {
		t.Fatalf("FailArtifact() error = %v", err)
	}
	if failed.State != artifact.StateFailed || failed.SizeBytes != record.SizeBytes ||
		failed.SHA256 != nil || failed.SealedAt != nil {
		t.Errorf("failed artifact = %#v", failed)
	}
	if _, err := database.FailArtifact(ctx, record.ID); err != nil {
		t.Fatalf("repeated FailArtifact() error = %v", err)
	}
	if _, err := database.SealArtifact(
		ctx,
		record.ID,
		record.SizeBytes,
		strings.Repeat("a", 64),
		createdAt.Add(2*time.Minute),
	); !errors.Is(err, artifact.ErrSealConflict) {
		t.Errorf("SealArtifact() error = %v, want conflict", err)
	}
}

func TestFailedLogRetentionDeletesChunkMetadataIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	createdAt := time.Date(2026, time.October, 17, 12, 0, 0, 0, time.UTC)
	runID := createArtifactTestRun(t, ctx, database, createdAt)
	record := artifact.Artifact{
		ID:             uuid.New(),
		RunID:          runID,
		Name:           "log",
		Kind:           artifact.KindLog,
		State:          artifact.StateOpen,
		MediaType:      "text/plain; charset=utf-8",
		RetentionState: artifact.RetentionRetained,
		CreatedAt:      createdAt.Add(time.Minute),
	}
	if _, err := database.CreateArtifact(ctx, record); err != nil {
		t.Fatalf("create log Artifact: %v", err)
	}

	chunkKey := "runs/retention/artifacts/log/chunks/0-a"
	chunk := artifact.LogChunk{
		ArtifactID: record.ID,
		SizeBytes:  21,
		SHA256:     strings.Repeat("a", 64),
		ObjectKey:  chunkKey,
		CreatedAt:  createdAt.Add(2 * time.Minute),
	}
	if _, err := database.CreateLogChunk(ctx, chunk); err != nil {
		t.Fatalf("create log chunk: %v", err)
	}
	if _, err := database.FailArtifact(ctx, record.ID); err != nil {
		t.Fatalf("fail log Artifact: %v", err)
	}

	expired, err := database.ExpireArtifacts(ctx, createdAt.Add(24*time.Hour), 10)
	if err != nil {
		t.Fatalf("expire failed log with active Run: %v", err)
	}
	if len(expired) != 0 {
		t.Fatalf("expired failed log with active Run = %#v", expired)
	}

	finishedAt := createdAt.Add(3 * time.Minute)
	if _, err := database.CancelRun(ctx, runID, finishedAt, nil); err != nil {
		t.Fatalf("finish failed-log Run: %v", err)
	}
	expired, err = database.ExpireArtifacts(ctx, finishedAt.Add(time.Hour), 10)
	if err != nil {
		t.Fatalf("expire failed log: %v", err)
	}
	if len(expired) != 1 || expired[0].ID != record.ID ||
		expired[0].RetentionState != artifact.RetentionExpired {
		t.Fatalf("expired failed log = %#v", expired)
	}

	keys, err := database.ListArtifactObjectKeys(ctx, record.ID)
	if err != nil || !slices.Equal(keys, []string{chunkKey}) {
		t.Fatalf("failed log object keys = %v, error = %v", keys, err)
	}
	orphans, err := database.ListOrphanArtifactObjectKeys(ctx, []string{chunkKey, "runs/unreferenced"})
	if err != nil || !slices.Equal(orphans, []string{"runs/unreferenced"}) {
		t.Fatalf("orphan lookup with referenced log chunk = %v, error %v", orphans, err)
	}
	if err := database.MarkArtifactDeleted(ctx, record.ID); err != nil {
		t.Fatalf("mark failed log deleted: %v", err)
	}

	var chunkCount int
	if err := database.pool.QueryRow(
		ctx,
		`SELECT count(*) FROM artifact_log_chunks WHERE artifact_id = $1`,
		record.ID,
	).Scan(&chunkCount); err != nil {
		t.Fatalf("count retained log chunks: %v", err)
	}
	if chunkCount != 0 {
		t.Errorf("retained log chunks = %d, want 0", chunkCount)
	}
}

func TestArtifactRetentionPersistenceIntegration(t *testing.T) {
	ctx, _, database := openIntegrationDatabase(t)
	defer database.Close()

	createdAt := time.Date(2026, time.October, 17, 12, 0, 0, 0, time.UTC)
	producerRunID := createArtifactTestRun(t, ctx, database, createdAt)
	objectKey := "runs/retention/artifacts/plan/content-a"
	digest := strings.Repeat("a", 64)
	sealedAt := createdAt.Add(time.Hour)
	record := artifact.Artifact{
		ID:             uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1600"),
		RunID:          producerRunID,
		Name:           "plan",
		Kind:           artifact.KindOutput,
		State:          artifact.StateSealed,
		MediaType:      infrastructure.TerraformPlanMediaType,
		SizeBytes:      128,
		SHA256:         &digest,
		Sensitive:      true,
		ObjectKey:      &objectKey,
		RetentionState: artifact.RetentionRetained,
		CreatedAt:      sealedAt,
		SealedAt:       &sealedAt,
	}
	report := testArtifactReport(
		t,
		record.ID,
		"runs/retention/artifacts/plan/reports/terraform-plan-v1-a.json",
		sealedAt,
	)
	if _, err := database.CreateArtifactWithReport(ctx, record, report); err != nil {
		t.Fatalf("create retained Artifact: %v", err)
	}
	staleObjectKey := "runs/retention/artifacts/stale/content-b"
	stale := record
	stale.ID = uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1602")
	stale.Name = "stale"
	stale.ObjectKey = &staleObjectKey
	if _, err := database.CreateArtifact(ctx, stale); err != nil {
		t.Fatalf("create stale Artifact candidate: %v", err)
	}
	expired, err := database.ExpireArtifacts(ctx, sealedAt.Add(time.Hour), 10)
	if err != nil {
		t.Fatalf("ExpireArtifacts() with active producer error = %v", err)
	}
	if len(expired) != 0 {
		t.Fatalf("ExpireArtifacts() with active producer = %#v, want none", expired)
	}
	if _, err := database.CancelRun(ctx, producerRunID, sealedAt.Add(time.Minute), nil); err != nil {
		t.Fatalf("finish producing Run: %v", err)
	}

	candidate, err := database.GetArtifactInputCandidate(ctx, record.ID)
	if err != nil {
		t.Fatalf("GetArtifactInputCandidate() error = %v", err)
	}
	staleCandidate, err := database.GetArtifactInputCandidate(ctx, stale.ID)
	if err != nil {
		t.Fatalf("GetArtifactInputCandidate(stale) error = %v", err)
	}
	consumerRunID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1601")
	_, err = database.CreateRun(ctx, run.Run{
		ID: consumerRunID, Phase: run.PhaseQueued, Review: run.Review{State: run.ReviewStateNotRequired},
		TargetID:     candidate.TargetID,
		RepositoryID: candidate.RepositoryID, CatalogRevisionID: candidate.CatalogRevisionID,
		CommitSHA: candidate.CommitSHA, TargetName: candidate.TargetName, ActionName: "apply",
		Parameters: map[string]any{}, PlacementName: "infrastructure", ClusterName: "colo",
		Source: run.Source{Type: run.SourceTypeAPI}, RequestDigest: strings.Repeat("f", 64),
		Snapshot: run.Snapshot{
			Action: catalog.EffectiveAction{Name: "apply", Intent: "reconcile"},
			Inputs: map[string]run.ArtifactInput{"plan": candidate},
		},
		CreatedAt: sealedAt.Add(2 * time.Minute),
	}, nil)
	if err != nil {
		t.Fatalf("create consuming Run: %v", err)
	}

	expired, err = database.ExpireArtifacts(ctx, sealedAt.Add(time.Hour), 10)
	if err != nil {
		t.Fatalf("ExpireArtifacts() with active consumer error = %v", err)
	}
	if len(expired) != 1 || expired[0].ID != stale.ID {
		t.Fatalf("ExpireArtifacts() with active consumer = %#v, want only stale candidate", expired)
	}

	_, err = database.CreateRun(ctx, run.Run{
		ID: uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1603"), Phase: run.PhaseQueued,
		Review:       run.Review{State: run.ReviewStateNotRequired},
		TargetID:     staleCandidate.TargetID,
		RepositoryID: candidate.RepositoryID, CatalogRevisionID: candidate.CatalogRevisionID,
		CommitSHA: candidate.CommitSHA, TargetName: candidate.TargetName, ActionName: "apply",
		Parameters: map[string]any{}, PlacementName: "infrastructure", ClusterName: "colo",
		Source: run.Source{Type: run.SourceTypeAPI}, RequestDigest: strings.Repeat("e", 64),
		Snapshot: run.Snapshot{
			Action: catalog.EffectiveAction{Name: "apply", Intent: "reconcile"},
			Inputs: map[string]run.ArtifactInput{"stale": staleCandidate},
		},
		CreatedAt: sealedAt.Add(3 * time.Minute),
	}, nil)
	if !errors.Is(err, run.ErrInvalidInputs) {
		t.Fatalf("CreateRun() with expired input error = %v, want invalid inputs", err)
	}

	if _, err := database.CancelRun(ctx, consumerRunID, sealedAt.Add(4*time.Minute), nil); err != nil {
		t.Fatalf("finish consuming Run: %v", err)
	}
	expired, err = database.ExpireArtifacts(ctx, sealedAt.Add(time.Hour), 10)
	if err != nil {
		t.Fatalf("ExpireArtifacts() error = %v", err)
	}
	if len(expired) != 1 || expired[0].ID != record.ID ||
		expired[0].RetentionState != artifact.RetentionExpired {
		t.Fatalf("ExpireArtifacts() = %#v", expired)
	}

	keys, err := database.ListArtifactObjectKeys(ctx, record.ID)
	wantKeys := []string{objectKey, report.ProjectionObjectKey}
	slices.Sort(wantKeys)
	if err != nil || !slices.Equal(keys, wantKeys) {
		t.Fatalf("ListArtifactObjectKeys() = %v, error = %v", keys, err)
	}
	missing := "runs/retention/unreferenced"
	candidates := []string{missing, objectKey, report.ProjectionObjectKey, missing}
	orphans, err := database.ListOrphanArtifactObjectKeys(ctx, candidates)
	if err != nil || !slices.Equal(orphans, []string{missing}) {
		t.Fatalf("orphans while expired = %v, error %v", orphans, err)
	}

	if err := database.MarkArtifactDeleted(ctx, record.ID); err != nil {
		t.Fatalf("MarkArtifactDeleted() error = %v", err)
	}
	deleted, err := database.GetArtifact(ctx, record.ID)
	if err != nil {
		t.Fatalf("GetArtifact() after delete error = %v", err)
	}
	if deleted.RetentionState != artifact.RetentionDeleted || deleted.ObjectKey != nil {
		t.Errorf("deleted Artifact metadata = %#v", deleted)
	}
	orphans, err = database.ListOrphanArtifactObjectKeys(ctx, candidates)
	slices.Sort(orphans)
	wantOrphans := []string{objectKey, report.ProjectionObjectKey, missing}
	slices.Sort(wantOrphans)
	if err != nil || !slices.Equal(orphans, wantOrphans) {
		t.Fatalf("orphans after deletion = %v, error %v, want %v", orphans, err, wantOrphans)
	}
}

func createArtifactTestRun(t *testing.T, ctx context.Context, database *Database, createdAt time.Time) uuid.UUID {
	t.Helper()

	repositoryID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1400")
	revisionID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1401")
	runID := uuid.MustParse("018f90ff-9fd8-7b5f-b7e1-f32ff54c1402")
	_, err := database.CreateRepository(ctx, repository.Repository{
		ID:             repositoryID,
		Name:           "artifact-test",
		CloneURL:       "https://github.com/example/artifact-test.git",
		Branch:         "main",
		CommitIndexing: repository.CommitIndexingObservedHeads,
		CreatedAt:      createdAt,
	})
	if err != nil {
		t.Fatalf("create repository: %v", err)
	}

	refresh := successfulCatalogRefresh(
		"0123456789abcdef0123456789abcdef01234567",
		createdAt.Add(time.Second),
		revisionID,
	)
	refresh.Revision.Catalog = persistedCatalog("1.14.3")
	if err := database.RecordRepositoryRefresh(ctx, repositoryID, refresh); err != nil {
		t.Fatalf("record catalog refresh: %v", err)
	}

	_, err = database.CreateRun(ctx, run.Run{
		ID:                       runID,
		Phase:                    run.PhaseQueued,
		Review:                   run.Review{State: run.ReviewStateNotRequired},
		TargetID:                 activeTargetID(t, database, repositoryID, "network"),
		RepositoryID:             repositoryID,
		CatalogRevisionID:        revisionID,
		CommitSHA:                refresh.Commit.SHA,
		TargetRelevanceCommitSHA: &refresh.Commit.SHA,
		TargetName:               "network",
		ActionName:               "preview",
		Parameters:               map[string]any{},
		PlacementName:            "infrastructure",
		ClusterName:              "colo",
		Source:                   run.Source{Type: run.SourceTypeManual},
		RequestDigest:            strings.Repeat("c", 64),
		Snapshot: run.Snapshot{
			Repository: run.RepositorySnapshot{
				Name:     "artifact-test",
				CloneURL: "https://github.com/example/artifact-test.git",
				Branch:   "main",
			},
			Target: refresh.Revision.Catalog.Targets[0],
			Action: catalog.EffectiveAction{
				Intent: "preview",
				Name:   "preview",
				Artifacts: map[string]catalog.Artifact{
					"plan": {
						Path:      "plan.tfplan",
						MediaType: "application/octet-stream",
						Sensitive: true,
					},
					"plan-report": {
						Path:      "plan.json",
						MediaType: infrastructure.TerraformPlanMediaType,
						Sensitive: true,
					},
				},
			},
			Runtime: refresh.Revision.Catalog.Runtimes[0],
			Placement: run.PlacementSnapshot{
				Name:         "infrastructure",
				ClusterName:  "colo",
				JobNamespace: "slipramp-jobs",
			},
		},
		CreatedAt: createdAt.Add(2 * time.Second),
	}, nil)
	if err != nil {
		t.Fatalf("create Run: %v", err)
	}

	return runID
}

func testArtifactReport(
	t *testing.T,
	artifactID uuid.UUID,
	projectionObjectKey string,
	createdAt time.Time,
) runreport.ArtifactReport {
	t.Helper()

	report, err := infrastructure.DecodeTerraformPlan(strings.NewReader(`{
		"format_version":"1.0",
		"terraform_version":"1.14.3",
		"resource_changes":[{
			"address":"example.main",
			"mode":"managed",
			"type":"example",
			"name":"main",
			"provider_name":"registry.example.com/example/provider",
			"change":{"actions":["create"]}
		}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	projection, err := model.Encode(report)
	if err != nil {
		t.Fatal(err)
	}
	metadata, err := runreport.NewArtifactReport(
		artifactID,
		report,
		projectionObjectKey,
		projection,
		createdAt,
	)
	if err != nil {
		t.Fatal(err)
	}

	return metadata
}

func integrationArtifactObjects(t *testing.T, ctx context.Context) *objectstore.Store {
	t.Helper()
	endpoint := os.Getenv("TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("TEST_S3_ENDPOINT is not set")
	}

	objectConfig := objectstore.DefaultConfig()
	objectConfig.Endpoint = endpoint
	objectConfig.Region = os.Getenv("TEST_S3_REGION")
	objectConfig.Bucket = os.Getenv("TEST_S3_BUCKET")
	objectConfig.AccessKeyID = os.Getenv("TEST_S3_ACCESS_KEY_ID")
	objectConfig.SecretAccessKey = os.Getenv("TEST_S3_SECRET_ACCESS_KEY")
	objects, err := objectstore.New(objectConfig)
	if err != nil {
		t.Fatalf("create object store: %v", err)
	}
	if err := objects.Check(ctx); err != nil {
		t.Fatalf("check object store: %v", err)
	}

	return objects
}
