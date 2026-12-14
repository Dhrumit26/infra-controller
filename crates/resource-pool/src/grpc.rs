// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

//! Bounded calls to the resource pool provider API with validated responses.
//!
//! [`crate::provider::ResourcePoolProvider`] uses this transport for gRPC
//! allocation, registration, recovery, and inspection. API startup shares its
//! connections; production gRPC selection retains its qualification gate.

mod config;
mod transport;

#[cfg(test)]
mod tests;
#[cfg(test)]
mod tls_tests;

use carbide_resource_pool_api::v1;
pub use config::{GrpcResourcePoolConfigError, ResourcePoolTlsConfig, validate_endpoint};
#[cfg(test)]
pub(crate) use tests::server as test_server;
use transport::Transport;
use url::Url;

use crate::provider::response;
pub use crate::provider::{
    CredentialFile, PreparationError, ResourcePoolProviderError as GrpcResourcePoolError, RpcError,
};

/// `GrpcResourcePoolBackend` executes one provider call per method invocation.
///
/// Requests must use the caller's saved identities and immutable inputs. This
/// client neither generates identities nor retries requests. Dropping a call
/// stops local waiting; it cannot undo work already received by the provider.
/// The caller must reconcile uncertain requests using its saved operation
/// identity. For an unattached attempt, a malformed recovery response requires
/// `Cancel` with that original identity and a valid terminal reply before cleanup
/// is confirmed. If release has already been requested, preserve that intent and
/// retry recovery; an invalid reply cannot confirm release.
///
/// Successful responses are checked for required fields, valid wire values,
/// and agreement with the request. The caller must separately check the saved
/// value domain, eligibility revision's declarations, consumer type, and routing
/// admission policy; those inputs are absent from the wire allocation request.
/// No provider assignments or eligibility definitions are cached here.
#[derive(Clone)]
pub struct GrpcResourcePoolBackend {
    transport: Transport,
}

impl GrpcResourcePoolBackend {
    /// `new` checks local endpoint and TLS settings without connecting or reading
    /// credentials. Calls read configured credential files before channel reuse.
    /// Each call has a ten-second total deadline, including waiting for the
    /// credential refresh lock, reading credentials, connecting, and receiving
    /// the response body and trailers. Each connection attempt also has a
    /// five-second deadline covering DNS, TCP, and TLS. At most 32 calls run
    /// concurrently per shared client; additional calls return
    /// [`GrpcResourcePoolError::Busy`] without queuing.
    ///
    /// At most one credential/TLS preparation job is outstanding per shared client.
    /// Already-started filesystem calls can outlive cancellation or the deadline;
    /// the job retains the refresh lock until it finishes, so later calls wait
    /// within their own budgets without starting more preparation jobs. Runtime
    /// shutdown can still wait for a blocked filesystem call.
    /// With request/response streams open, HTTP/2 keepalive uses a ten-second
    /// interval and a five-second acknowledgement timeout. Idle connections do
    /// not send keepalive pings.
    ///
    /// Encoded requests and decoded responses are limited to 4 MiB each. HTTPS
    /// verifies TLS; HTTP is allowed without TLS settings.
    pub fn new(
        endpoint: Url,
        tls: Option<ResourcePoolTlsConfig>,
    ) -> Result<Self, GrpcResourcePoolError> {
        Ok(Self {
            transport: Transport::new(endpoint, tls)?,
        })
    }

    /// `describe` resolves an alias to nonempty provider and pool identities and a
    /// recognized value domain. Callers compare these with any saved binding.
    pub async fn describe(
        &self,
        request: v1::DescribeRequest,
    ) -> Result<v1::DescribeResponse, GrpcResourcePoolError> {
        let response = self
            .transport
            .call("describe", request, |mut client, request| async move {
                client.describe(request).await
            })
            .await?;
        response::describe(&response)?;
        Ok(response)
    }

    /// `define` acknowledges an immutable eligibility revision. It does not
    /// create inventory or establish that eligible values are available.
    pub async fn define(
        &self,
        request: v1::DefineRequest,
    ) -> Result<v1::DefineResponse, GrpcResourcePoolError> {
        self.transport
            .call("define", request, |mut client, request| async move {
                client.define(request).await
            })
            .await
    }

    /// `allocate` returns a ready assignment matching the complete operation.
    /// Omitted `requested_value` selects automatic mode; a present value requires
    /// that exact value in manual mode. Requests are sent unchanged so the
    /// provider can check saved inputs before validating a replayed body.
    pub async fn allocate(
        &self,
        request: v1::AllocateRequest,
    ) -> Result<v1::AllocateResponse, GrpcResourcePoolError> {
        let expected = request.clone();
        let response = self
            .transport
            .call("allocate", request, |mut client, request| async move {
                client.allocate(request).await
            })
            .await?;
        response::allocate(&expected, &response)?;
        Ok(response)
    }

    /// `allocate_exact` requires the returned value and operation to match the
    /// request. Either valid assignment mode is accepted; callers check the mode
    /// against the saved eligibility definition.
    pub async fn allocate_exact(
        &self,
        request: v1::AllocateExactRequest,
    ) -> Result<v1::AllocateExactResponse, GrpcResourcePoolError> {
        let expected = request.clone();
        let response = self
            .transport
            .call(
                "allocate_exact",
                request,
                |mut client, request| async move { client.allocate_exact(request).await },
            )
            .await?;
        response::allocate_exact(&expected, &response)?;
        Ok(response)
    }

    /// `recover` returns the state of the original operation without allocating.
    /// `Unknown` permits a delayed allocation to arrive. Only `Cancelled` and
    /// `Released` establish terminal cleanup; an allocated response is also checked
    /// against the queried pool and request identity.
    pub async fn recover(
        &self,
        request: v1::RecoverRequest,
    ) -> Result<v1::RecoverResponse, GrpcResourcePoolError> {
        let expected = request.clone();
        let response = self
            .transport
            .call("recover", request, |mut client, request| async move {
                client.recover(request).await
            })
            .await?;
        response::recover(&expected, &response)?;
        Ok(response)
    }

    /// `cancel` stops the original operation, including one not yet observed by
    /// the provider. A successful response must be `Pending`, `Cancelled`, or
    /// `Released`. `Pending` requires polling `recover` with the same identity.
    pub async fn cancel(
        &self,
        request: v1::CancelRequest,
    ) -> Result<v1::CancelResponse, GrpcResourcePoolError> {
        let expected = request.clone();
        let response = self
            .transport
            .call("cancel", request, |mut client, request| async move {
                client.cancel(request).await
            })
            .await?;
        response::cancel(&expected, &response)?;
        Ok(response)
    }

    /// `lookup` returns a valid active assignment for the requested pool and
    /// allocation handle. Callers compare its other fields with saved assignment
    /// data before attaching it to an entity.
    pub async fn lookup(
        &self,
        request: v1::LookupRequest,
    ) -> Result<v1::LookupResponse, GrpcResourcePoolError> {
        let expected = request.clone();
        let response = self
            .transport
            .call("lookup", request, |mut client, request| async move {
                client.lookup(request).await
            })
            .await?;
        response::lookup(&expected, &response)?;
        Ok(response)
    }

    /// `release` frees the identified allocation when its complete owner matches.
    /// `applied = false` is preserved and does not establish cleanup; use `recover`
    /// on the original operation when terminal confirmation is required.
    pub async fn release(
        &self,
        request: v1::ReleaseRequest,
    ) -> Result<v1::ReleaseResponse, GrpcResourcePoolError> {
        self.transport
            .call("release", request, |mut client, request| async move {
                client.release(request).await
            })
            .await
    }

    /// `stats` returns a present observation with checked automatic/manual totals.
    /// Unsupported or unavailable statistics remain RPC errors, never zeros.
    pub async fn stats(
        &self,
        request: v1::StatsRequest,
    ) -> Result<v1::StatsResponse, GrpcResourcePoolError> {
        let response = self
            .transport
            .call("stats", request, |mut client, request| async move {
                client.stats(request).await
            })
            .await?;
        response::stats(&response)?;
        Ok(response)
    }

    #[cfg(test)]
    pub(crate) fn with_timeouts(
        mut self,
        connect: std::time::Duration,
        call: std::time::Duration,
    ) -> Self {
        self.transport = self.transport.with_timeouts(connect, call);
        self
    }
}
