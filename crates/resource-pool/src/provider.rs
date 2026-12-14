// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

//! Bounded provider calls shared by registration, allocation, and inspection.

mod error;
pub(crate) mod response;
#[cfg(test)]
mod tests;

use std::future::Future;
use std::sync::Arc;
use std::time::Duration;

use carbide_resource_pool_api::v1;
use carbide_resource_pool_api::v1::resource_pool_server::ResourcePool;
pub use error::{CredentialFile, PreparationError, ResourcePoolProviderError, RpcError};
use model::resource_pool::ResourcePoolBackendKind;
use tokio::sync::Semaphore;
use tonic::{Request, Response, Status};

use crate::grpc::GrpcResourcePoolBackend;

// Leave time inside the REST activity budget for Core to save the result.
// Expiry stops waiting; it does not expire the provider reservation.
pub(crate) const CALL_TIMEOUT: Duration = Duration::from_secs(10);
// Clones share admission; excess calls fail immediately instead of queuing.
pub(crate) const MAX_IN_FLIGHT: usize = 32;
// Match the gRPC transport limit when saving definitions for either provider.
pub(crate) const MAX_MESSAGE_BYTES: usize = 4 * 1024 * 1024;

/// `ResourcePoolProvider` calls one provider without generating identities or
/// retrying requests. Clones share its connection or in-process service and
/// admission capacity. Both transports validate protocol fields and request
/// identity; callers check eligibility and consumer-specific requirements.
/// Core retains the saved request and decides when to recover or retry it.
#[derive(Clone)]
pub struct ResourcePoolProvider {
    backend: ProviderBackend,
}

#[derive(Clone)]
enum ProviderBackend {
    Grpc(GrpcResourcePoolBackend),
    Postgres {
        service: Arc<dyn ResourcePool>,
        in_flight: Arc<Semaphore>,
    },
}

impl From<GrpcResourcePoolBackend> for ResourcePoolProvider {
    fn from(backend: GrpcResourcePoolBackend) -> Self {
        Self {
            backend: ProviderBackend::Grpc(backend),
        }
    }
}

impl ResourcePoolProvider {
    /// `postgres` shares the PostgreSQL service and its admission capacity.
    /// Calls use `MAX_IN_FLIGHT` and `CALL_TIMEOUT`; cancellation stops waiting
    /// without proving rollback. Core recovers the saved operation before retrying.
    pub fn postgres(provider: impl ResourcePool + 'static) -> Self {
        Self {
            backend: ProviderBackend::Postgres {
                service: Arc::new(provider),
                in_flight: Arc::new(Semaphore::new(MAX_IN_FLIGHT)),
            },
        }
    }

    /// `kind` derives the binding kind from the selected implementation.
    pub fn kind(&self) -> ResourcePoolBackendKind {
        match &self.backend {
            ProviderBackend::Grpc(_) => ResourcePoolBackendKind::Grpc,
            ProviderBackend::Postgres { .. } => ResourcePoolBackendKind::Postgres,
        }
    }

    /// `supports_stats` excludes the PostgreSQL backend's unsupported query.
    /// A gRPC provider determines its own capability when called.
    pub fn supports_stats(&self) -> bool {
        matches!(self.backend, ProviderBackend::Grpc(_))
    }

    /// `describe` resolves an alias to validated authority, pool, and value domain.
    pub async fn describe(
        &self,
        request: v1::DescribeRequest,
    ) -> Result<v1::DescribeResponse, ResourcePoolProviderError> {
        match &self.backend {
            ProviderBackend::Grpc(provider) => provider.describe(request).await,
            ProviderBackend::Postgres { service, in_flight } => {
                let response =
                    in_process_call(in_flight, request, |request| service.describe(request))
                        .await?;
                response::describe(&response)?;
                Ok(response)
            }
        }
    }

    /// `define` acknowledges an immutable eligibility revision.
    /// The provider owns inventory separately from this definition.
    pub async fn define(
        &self,
        request: v1::DefineRequest,
    ) -> Result<v1::DefineResponse, ResourcePoolProviderError> {
        match &self.backend {
            ProviderBackend::Grpc(provider) => provider.define(request).await,
            ProviderBackend::Postgres { service, in_flight } => {
                in_process_call(in_flight, request, |request| service.define(request)).await
            }
        }
    }

    /// `allocate` returns an assignment matching the saved operation and selection.
    pub async fn allocate(
        &self,
        request: v1::AllocateRequest,
    ) -> Result<v1::AllocateResponse, ResourcePoolProviderError> {
        match &self.backend {
            ProviderBackend::Grpc(provider) => provider.allocate(request).await,
            ProviderBackend::Postgres { service, in_flight } => {
                let expected = request.clone();
                let response =
                    in_process_call(in_flight, request, |request| service.allocate(request))
                        .await?;
                response::allocate(&expected, &response)?;
                Ok(response)
            }
        }
    }

    /// `allocate_exact` returns the requested value with its original assignment mode.
    pub async fn allocate_exact(
        &self,
        request: v1::AllocateExactRequest,
    ) -> Result<v1::AllocateExactResponse, ResourcePoolProviderError> {
        match &self.backend {
            ProviderBackend::Grpc(provider) => provider.allocate_exact(request).await,
            ProviderBackend::Postgres { service, in_flight } => {
                let expected = request.clone();
                let response = in_process_call(in_flight, request, |request| {
                    service.allocate_exact(request)
                })
                .await?;
                response::allocate_exact(&expected, &response)?;
                Ok(response)
            }
        }
    }

    /// `recover` reads the original operation without allocating.
    /// Only `Cancelled` or `Released` confirms cleanup.
    pub async fn recover(
        &self,
        request: v1::RecoverRequest,
    ) -> Result<v1::RecoverResponse, ResourcePoolProviderError> {
        match &self.backend {
            ProviderBackend::Grpc(provider) => provider.recover(request).await,
            ProviderBackend::Postgres { service, in_flight } => {
                let expected = request.clone();
                let response =
                    in_process_call(in_flight, request, |request| service.recover(request)).await?;
                response::recover(&expected, &response)?;
                Ok(response)
            }
        }
    }

    /// `cancel` prevents the original operation from allocating.
    /// A pending reply requires recovery.
    pub async fn cancel(
        &self,
        request: v1::CancelRequest,
    ) -> Result<v1::CancelResponse, ResourcePoolProviderError> {
        match &self.backend {
            ProviderBackend::Grpc(provider) => provider.cancel(request).await,
            ProviderBackend::Postgres { service, in_flight } => {
                let expected = request.clone();
                let response =
                    in_process_call(in_flight, request, |request| service.cancel(request)).await?;
                response::cancel(&expected, &response)?;
                Ok(response)
            }
        }
    }

    /// `release` frees the matching allocation and owner.
    /// A false reply does not confirm cleanup.
    pub async fn release(
        &self,
        request: v1::ReleaseRequest,
    ) -> Result<v1::ReleaseResponse, ResourcePoolProviderError> {
        match &self.backend {
            ProviderBackend::Grpc(provider) => provider.release(request).await,
            ProviderBackend::Postgres { service, in_flight } => {
                in_process_call(in_flight, request, |request| service.release(request)).await
            }
        }
    }

    /// `stats` returns validated capacity.
    /// Unsupported statistics retain the `Unimplemented` status.
    pub async fn stats(
        &self,
        request: v1::StatsRequest,
    ) -> Result<v1::StatsResponse, ResourcePoolProviderError> {
        match &self.backend {
            ProviderBackend::Grpc(provider) => provider.stats(request).await,
            ProviderBackend::Postgres { service, in_flight } => {
                let response =
                    in_process_call(in_flight, request, |request| service.stats(request)).await?;
                response::stats(&response)?;
                Ok(response)
            }
        }
    }
}

async fn in_process_call<T, R, F>(
    in_flight: &Semaphore,
    request: T,
    call: impl FnOnce(Request<T>) -> F,
) -> Result<R, ResourcePoolProviderError>
where
    F: Future<Output = Result<Response<R>, Status>>,
{
    let _permit = in_flight
        .try_acquire()
        .map_err(|_| ResourcePoolProviderError::Busy)?;
    tokio::time::timeout(CALL_TIMEOUT, call(Request::new(request)))
        .await
        .map_err(|_| ResourcePoolProviderError::DeadlineExceeded)?
        .map(Response::into_inner)
        .map_err(|status| ResourcePoolProviderError::Rpc(status.into()))
}
