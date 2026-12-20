#!/bin/sh
# Read-only companion gate for a checkout containing the stage A main site.
set -eu
cd "$(dirname "$0")/../../backend"
GOPROXY=off go test -tags unit -race -count=1 -v -run '^(TestDispatch(PolicyMembershipAndFamily|ManualAdoptionAndCooldown|MandatoryCapabilitiesAndHistoricalSeed|ProcurementAndDelistingEvidence|RestoreOriginalScope|PublicationQueries|CompensationAndLeaseCAS|LLMApplyWire|LLMApprovedWriteAndReadback|DelistPlanDelayedApplyAndPlaza|DelistValidationAndSpecCompatibility)|TestModelPlazaMediaTemporaryRecoveryAndRegistryFence|TestCCVideoDispatchOnceAndArchive)$' ./internal/service
