BUILDER_IMG_TAG = infrastructure-agent-builder
FIPS?=

.PHONY: ci/deps
ci/deps:GH_ARCH ?= amd64
ci/deps:
	@docker build -t $(BUILDER_IMG_TAG) --build-arg GH_ARCH=$(GH_ARCH) -f $(CURDIR)/build/Dockerfile $(CURDIR)

.PHONY: ci/validate
ci/validate: ci/deps
	@docker run --rm -t \
			--name "infrastructure-agent-validate" \
			-v $(CURDIR):/go/src/github.com/newrelic/infrastructure-agent \
			-w /go/src/github.com/newrelic/infrastructure-agent \
			$(BUILDER_IMG_TAG) make validate

.PHONY : ci/build
ci/build: ci/deps
ifdef TAG
	@docker run --rm -t \
			--name "infrastructure-agent-test-build" \
			-v $(CURDIR):/go/src/github.com/newrelic/infrastructure-agent \
			-w /go/src/github.com/newrelic/infrastructure-agent \
			-e TAG \
			-e SNAPSHOT=true \
			$(BUILDER_IMG_TAG) make release/build
else
	@echo "===  [ci/build] TAG env variable expected to be set"
	exit 1
endif

.PHONY: ci/unit-test
ci/unit-test: ci/deps
	@docker run --rm -t \
			--name "infrastructure-agent-test-coverage" \
			-v $(CURDIR):/go/src/github.com/newrelic/infrastructure-agent \
			-w /go/src/github.com/newrelic/infrastructure-agent \
			--env CI \
			$(BUILDER_IMG_TAG) make unit-test-with-coverage

.PHONY: ci/snyk-test
ci/snyk-test:
	@docker run --rm -t \
			--name "infrastructure-agent-snyk-test" \
			-v $(CURDIR):/go/src/github.com/newrelic/infrastructure-agent \
			-w /go/src/github.com/newrelic/infrastructure-agent \
			-e SNYK_TOKEN \
			-e GOFLAGS="-buildvcs=false" \
			-e GOTOOLCHAIN=auto \
			snyk/snyk:golang snyk test --severity-threshold=high

.PHONY: ci/tools-test
ci/tools-test: ci/deps
	@docker run --rm -t \
			--name "infrastructure-agent-test-coverage" \
			-v $(CURDIR):/go/src/github.com/newrelic/infrastructure-agent \
			-w /go/src/github.com/newrelic/infrastructure-agent \
			$(BUILDER_IMG_TAG) make tools-test

.PHONY : ci/prerelease/linux
ci/prerelease/linux:
	TARGET_OS=linux $(MAKE) ci/prerelease

.PHONY : ci/prerelease/linux-fips
ci/prerelease/linux-fips:
	TARGET_OS=linux-fips $(MAKE) ci/prerelease

.PHONY : ci/prerelease/linux-amd64
ci/prerelease/linux-amd64:
	TARGET_OS=linux-amd64 $(MAKE) ci/prerelease

.PHONY : ci/prerelease/linux-arm
ci/prerelease/linux-arm:
	TARGET_OS=linux-arm $(MAKE) ci/prerelease

.PHONY : ci/prerelease/linux-arm64
ci/prerelease/linux-arm64:
	TARGET_OS=linux-arm64 $(MAKE) ci/prerelease

.PHONY : ci/prerelease/linux-legacy
ci/prerelease/linux-legacy:
	TARGET_OS=linux-legacy $(MAKE) ci/prerelease

.PHONY : ci/prerelease/linux-for-docker
ci/prerelease/linux-for-docker:
	TARGET_OS=linux-for-docker $(MAKE) ci/prerelease

.PHONY : ci/prerelease/linux-for-docker-fips
ci/prerelease/linux-for-docker-fips:
	TARGET_OS=linux-for-docker-fips $(MAKE) ci/prerelease


.PHONY : ci/prerelease/macos
ci/prerelease/macos:
ifdef TAG
	PRERELEASE=true \
	SNAPSHOT=false \
		$(MAKE) release-macos
else
	@echo "===> infrastructure-agent ===  [ci/prerelease/macos] TAG env variable expected to be set"
	exit 1
endif

.PHONY : ci/prerelease
ci/prerelease: ci/deps
ifdef TAG
	@docker run --rm -t \
			--name "infrastructure-agent-prerelease" \
			-v $(CURDIR):/go/src/github.com/newrelic/infrastructure-agent \
            -w /go/src/github.com/newrelic/infrastructure-agent \
			-e PRERELEASE=true \
			-e GITHUB_TOKEN \
			-e TAG \
			-e GPG_MAIL \
			-e GPG_PASSPHRASE \
			-e GPG_PRIVATE_KEY_BASE64 \
			-e SNAPSHOT=false \
			-e FIPS=$(FIPS) \
			$(BUILDER_IMG_TAG) make release-${TARGET_OS}
else
	@echo "===> infrastructure-agent ===  [ci/prerelease/linux] TAG env variable expected to be set"
	exit 1
endif

.PHONY : ci/prerelease-publish
ci/prerelease-publish: ci/deps
ifdef TAG
	# avoid container network errors in GHA runners
	@echo "Creating iptables rule to drop invalid packages"
	@$(shell @sudo iptables -D INPUT -i eth0 -m state --state INVALID -j DROP 2>/dev/null)
	@sudo iptables -A INPUT -i eth0 -m state --state INVALID -j DROP

	@docker run --rm -t \
			--name "infrastructure-agent-prerelease-publish" \
			-v $(CURDIR):/go/src/github.com/newrelic/infrastructure-agent \
            -w /go/src/github.com/newrelic/infrastructure-agent \
			-e GITHUB_TOKEN \
			-e TAG \
			$(BUILDER_IMG_TAG) make release-publish

else
	@echo "===> infrastructure-agent ===  [ci/prerelease-publish] TAG env variable expected to be set"
	exit 1
endif

.PHONY : dev/release/pkg
dev/release/pkg: ci/deps
	@docker run --rm -t \
			--name "infrastructure-agent-prerelease" \
			-v $(CURDIR):/go/src/github.com/newrelic/infrastructure-agent \
            -w /go/src/github.com/newrelic/infrastructure-agent \
			-e TAG=0.0.0 \
			-e SNAPSHOT=true \
			$(BUILDER_IMG_TAG) make release/pkg-linux

.PHONY : ci/validate-aws-credentials
ci/validate-aws-credentials:
ifndef AWS_PROFILE
	@echo "AWS_PROFILE variable must be provided"
	exit 1
endif
ifndef AWS_REGION
	@echo "AWS_REGION variable must be provided"
	exit 1
endif

# The trailing slash on the `rm` paths keeps infrastructure_agent_v2/ out of the match. The CLI prefixes each filter
# with the folder being processed, so the filters are relative to infrastructure_agent/; `rm` excludes the same
# folders as `cp`, so beta/ and test/ in the target are neither deleted nor overwritten.
.PHONY : ci/sync-s3/staging
ci/sync-s3/staging: ci/validate-aws-credentials
	@aws s3 rm --recursive --exclude 'beta/*' --exclude 'test/*' s3://nr-downloads-ohai-staging/infrastructure_agent/
	@aws s3 cp --recursive --copy-props metadata-directive --exclude 'beta/*' --exclude 'test/*' --exclude '*/newrelic-infra.repo' s3://nr-downloads-main/infrastructure_agent/ s3://nr-downloads-ohai-staging/infrastructure_agent/

# infrastructure_agent_v2/ <- infrastructure_agent/ inside one bucket (same region).
# `aws s3 sync --delete` mirrors the folder and can be run again if it is cut short, instead of `rm` + `cp`.
# The CLI prefixes each filter with the source folder, so these filters are relative to infrastructure_agent/.
S3_V2_FILTERS := --exclude 'beta/*' --exclude 'test/*' --exclude '*/newrelic-infra.repo'

.PHONY : ci/sync-s3/staging-v2-from-v1
ci/sync-s3/staging-v2-from-v1: ci/validate-aws-credentials
	@aws s3 sync s3://nr-downloads-ohai-staging/infrastructure_agent/ s3://nr-downloads-ohai-staging/infrastructure_agent_v2/ --copy-props metadata-directive --delete --no-progress $(S3_V2_FILTERS)

.PHONY : ci/sync-s3/production-v2-from-v1
ci/sync-s3/production-v2-from-v1: ci/validate-aws-credentials
	@aws s3 sync s3://nr-downloads-main/infrastructure_agent/ s3://nr-downloads-main/infrastructure_agent_v2/ --copy-props metadata-directive --delete --no-progress $(S3_V2_FILTERS)

# Hard version of the two targets above, `rm` + `cp` instead of `sync`.
# `aws s3 sync` only compares size and modification time, so a file that has the same size in both folders and is
# newer in infrastructure_agent_v2/ is skipped even when its content differs (e.g. apt InRelease/Release/Release.gpg
# or yum repomd.xml left behind by a failed publish). Here everything is copied again.
# The folder is empty or partial while it runs, so clients can fail until it ends, and it is not safe to resume.
# Nothing is deleted when infrastructure_agent/ is empty.
.PHONY : ci/sync-s3/staging-v2-from-v1-hard
ci/sync-s3/staging-v2-from-v1-hard: ci/validate-aws-credentials
	@test -n "$$(aws s3 ls s3://nr-downloads-ohai-staging/infrastructure_agent/ | head -n 1)" || { echo "s3://nr-downloads-ohai-staging/infrastructure_agent/ is empty, refusing to delete infrastructure_agent_v2/"; exit 1; }
	@aws s3 rm --recursive $(S3_V2_FILTERS) s3://nr-downloads-ohai-staging/infrastructure_agent_v2/
	@aws s3 cp --recursive --copy-props metadata-directive --no-progress $(S3_V2_FILTERS) s3://nr-downloads-ohai-staging/infrastructure_agent/ s3://nr-downloads-ohai-staging/infrastructure_agent_v2/

.PHONY : ci/sync-s3/production-v2-from-v1-hard
ci/sync-s3/production-v2-from-v1-hard: ci/validate-aws-credentials
	@test -n "$$(aws s3 ls s3://nr-downloads-main/infrastructure_agent/ | head -n 1)" || { echo "s3://nr-downloads-main/infrastructure_agent/ is empty, refusing to delete infrastructure_agent_v2/"; exit 1; }
	@aws s3 rm --recursive $(S3_V2_FILTERS) s3://nr-downloads-main/infrastructure_agent_v2/
	@aws s3 cp --recursive --copy-props metadata-directive --no-progress $(S3_V2_FILTERS) s3://nr-downloads-main/infrastructure_agent/ s3://nr-downloads-main/infrastructure_agent_v2/

# Same as ci/sync-s3/staging, for infrastructure_agent_v2/, but with `sync --delete` instead of `rm` + `cp`
# so staging is never left empty and the target can be run again if it is cut short.
# Filters are relative to the source folder (infrastructure_agent_v2/).
.PHONY : ci/sync-s3/staging-v2
ci/sync-s3/staging-v2: ci/validate-aws-credentials
	@aws s3 sync s3://nr-downloads-main/infrastructure_agent_v2/ s3://nr-downloads-ohai-staging/infrastructure_agent_v2/ --copy-props metadata-directive --delete --no-progress $(S3_V2_FILTERS)

.PHONY : ci/sync-s3/staging-v1-from-v2
ci/sync-s3/staging-v1-from-v2: ci/validate-aws-credentials
	@aws s3 sync s3://nr-downloads-ohai-staging/infrastructure_agent_v2/ s3://nr-downloads-ohai-staging/infrastructure_agent/ --copy-props metadata-directive --delete --no-progress $(S3_V2_FILTERS)

.PHONY : ci/sync-s3/production-v1-from-v2
ci/sync-s3/production-v1-from-v2: ci/validate-aws-credentials
	@aws s3 sync s3://nr-downloads-main/infrastructure_agent_v2/ s3://nr-downloads-main/infrastructure_agent/ --copy-props metadata-directive --delete --no-progress $(S3_V2_FILTERS)

.PHONY : ci/sync-s3/testing
ci/sync-s3/testing: ci/validate-aws-credentials
	@aws s3 rm --recursive --exclude 'beta/*' --exclude 'test/*' s3://nr-downloads-ohai-testing/infrastructure_agent/
	@aws s3 cp --recursive --copy-props metadata-directive --exclude 'beta/*' --exclude 'test/*' --exclude '*/newrelic-infra.repo' s3://nr-downloads-main/infrastructure_agent/ s3://nr-downloads-ohai-testing/infrastructure_agent/

.PHONY : ci/sync-s3/preview-staging
ci/sync-s3/preview-staging: ci/validate-aws-credentials
	@aws s3 rm --recursive s3://nr-downloads-ohai-staging/preview
	@aws s3 cp --recursive --copy-props metadata-directive --exclude '*/newrelic-infra.repo' s3://nr-downloads-main/preview/ s3://nr-downloads-ohai-staging/preview/

# Cross-region sync of the OHAI batch-publish buckets, folder infrastructure_agent/ only.
# The batch buckets are in us-east-2 and the existing ones in us-east-1, so every target passes
# --source-region and --region (server side copy).
# Same filters as ci/sync-s3/staging. Unlike it, this uses `aws s3 sync --delete` (mirror) instead of
# `rm` + `cp`: a run that is cut short (job time limit, expired credentials, network) can be run again and
# resumes, instead of starting from an emptied target.
# Naming: <target>-from-<source>.
# The CLI prefixes each filter with the folder being synced, so the filters are relative to infrastructure_agent/.
S3_EXISTING_BUCKETS_REGION ?= us-east-1
S3_BATCH_BUCKETS_REGION ?= us-east-2
S3_SYNC_FILTERS := --exclude 'beta/*' --exclude 'test/*' --exclude '*/newrelic-infra.repo'

# $(1) source bucket, $(2) source region, $(3) target bucket, $(4) target region
define S3_SYNC_CROSS_REGION
aws s3 sync s3://$(1)/infrastructure_agent/ s3://$(3)/infrastructure_agent/ --source-region $(2) --region $(4) --copy-props metadata-directive --delete --no-progress $(S3_SYNC_FILTERS)
endef

.PHONY : ci/sync-s3/batch-staging-from-staging
ci/sync-s3/batch-staging-from-staging: ci/validate-aws-credentials
	@$(call S3_SYNC_CROSS_REGION,nr-downloads-ohai-staging,$(S3_EXISTING_BUCKETS_REGION),nr-downloads-ohai-batch-staging,$(S3_BATCH_BUCKETS_REGION))

.PHONY : ci/sync-s3/batch-prod-from-prod
ci/sync-s3/batch-prod-from-prod: ci/validate-aws-credentials
	@$(call S3_SYNC_CROSS_REGION,nr-downloads-main,$(S3_EXISTING_BUCKETS_REGION),nr-downloads-ohai-batch-prod,$(S3_BATCH_BUCKETS_REGION))

.PHONY : ci/sync-s3/batch-staging-from-batch-prod
ci/sync-s3/batch-staging-from-batch-prod: ci/validate-aws-credentials
	@$(call S3_SYNC_CROSS_REGION,nr-downloads-ohai-batch-prod,$(S3_BATCH_BUCKETS_REGION),nr-downloads-ohai-batch-staging,$(S3_BATCH_BUCKETS_REGION))

.PHONY: ci/third-party-notices-check
ci/third-party-notices-check: ci/deps
	@docker run --rm -t \
			--name "infrastructure-agent-third-party-notices" \
			-v $(CURDIR):/go/src/github.com/newrelic/infrastructure-agent \
			-w /go/src/github.com/newrelic/infrastructure-agent \
			$(BUILDER_IMG_TAG) make third-party-notices-check

.PHONY: ci/license-header-check
ci/license-header-check: ci/deps
	@docker run --rm -t \
			--name "infrastructure-agent-header-licenses" \
			-v $(CURDIR):/go/src/github.com/newrelic/infrastructure-agent \
			-w /go/src/github.com/newrelic/infrastructure-agent \
			$(BUILDER_IMG_TAG) make checklicense
