// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

use std::sync::Arc;
use std::sync::atomic::Ordering;

use carbide_resource_pool_api::v1;
use model::resource_pool::ResourcePoolBackendKind;
use tokio::task::JoinSet;

use super::{CALL_TIMEOUT, MAX_IN_FLIGHT, ResourcePoolProvider, ResourcePoolProviderError};
use crate::grpc::test_server::{Fault, FaultProvider, Gate, MalformedResponse, pool, provider};

#[tokio::test]
async fn in_process_recovery_validates_identity_and_preserves_status() {
    struct Case {
        name: &'static str,
        fault: Fault,
        check: fn(&ResourcePoolProviderError) -> bool,
    }

    for case in [
        Case {
            name: "another request cannot confirm recovery",
            fault: Fault::Malformed(MalformedResponse::Recover),
            check: |error| matches!(error, ResourcePoolProviderError::InvalidResponse(_)),
        },
        Case {
            name: "provider status keeps its code without exposing its message",
            fault: Fault::RecoverStatus(tonic::Code::Unavailable),
            check: |error| {
                matches!(error, ResourcePoolProviderError::Rpc(status)
                    if status.code() == tonic::Code::Unavailable
                        && !error.to_string().contains("injected recovery status")
                        && !format!("{error:?}").contains("injected recovery status"))
            },
        },
    ] {
        let provider = ResourcePoolProvider::postgres(FaultProvider::new(provider(), case.fault));
        assert_eq!(provider.kind(), ResourcePoolBackendKind::Postgres);
        let error = provider
            .recover(v1::RecoverRequest {
                operation_identity: Some(v1::OperationIdentity {
                    pool: Some(pool()),
                    request_id: "unobserved-request".into(),
                }),
            })
            .await
            .expect_err(case.name);
        assert!((case.check)(&error), "{}: {error:?}", case.name);
    }
}

/// A mutating reply must pass the same validation as gRPC, while its actual
/// committed assignment remains recoverable through the original request.
#[tokio::test]
async fn in_process_allocation_rejects_a_mismatched_reply() {
    use crate::grpc::test_server::{definition, operation};

    let service = FaultProvider::new(provider(), Fault::MismatchedOperation);
    let provider = ResourcePoolProvider::postgres(service.clone());
    provider.define(definition()).await.expect("define pool");
    let operation = operation("in-process-mismatched");
    assert!(matches!(
        provider
            .allocate(v1::AllocateRequest {
                operation: Some(operation.clone()),
                requested_value: None,
            })
            .await,
        Err(ResourcePoolProviderError::InvalidResponse(_))
    ));
    let committed = service
        .committed
        .lock()
        .expect("committed assignment")
        .clone()
        .expect("provider committed before replying");
    let recovered = provider
        .recover(v1::RecoverRequest {
            operation_identity: Some(v1::OperationIdentity {
                pool: operation.pool,
                request_id: operation.request_id,
            }),
        })
        .await
        .expect("recover original assignment");
    assert_eq!(
        recovered.operation_status.expect("operation status").state,
        Some(v1::operation_status::State::Allocated(committed))
    );
    assert_eq!(service.allocation_calls.load(Ordering::SeqCst), 1);
}

#[tokio::test(start_paused = true)]
async fn in_process_clones_bound_calls_and_release_capacity_when_waiting_stops() {
    enum Stop {
        Deadline,
        Cancellation,
    }

    let gate = Arc::new(Gate::default());
    let provider = ResourcePoolProvider::postgres(FaultProvider::new(
        provider(),
        Fault::StallDescription(gate.clone()),
    ));
    let mut expected_calls = 0;
    for stop in [Stop::Deadline, Stop::Cancellation] {
        let mut tasks = JoinSet::new();
        for _ in 0..MAX_IN_FLIGHT {
            let clone = provider.clone();
            tasks.spawn(async move {
                clone
                    .describe(v1::DescribeRequest {
                        pool_alias: pool().pool_id,
                    })
                    .await
            });
            tokio::select! {
                () = gate.entered.notified() => {},
                result = tasks.join_next() => {
                    panic!("provider call ended before entering the gate: {result:?}");
                }
                () = tokio::time::sleep(CALL_TIMEOUT) => {
                    panic!("provider call did not enter the gate");
                }
            }
            expected_calls += 1;
        }

        assert!(matches!(
            provider
                .describe(v1::DescribeRequest {
                    pool_alias: pool().pool_id,
                })
                .await,
            Err(ResourcePoolProviderError::Busy)
        ));
        assert_eq!(gate.calls.load(Ordering::SeqCst), expected_calls);

        match stop {
            Stop::Deadline => tokio::time::advance(CALL_TIMEOUT).await,
            Stop::Cancellation => tasks.abort_all(),
        }
        while let Some(result) = tasks.join_next().await {
            match stop {
                Stop::Deadline => assert!(matches!(
                    result.expect("join timed-out call"),
                    Err(ResourcePoolProviderError::DeadlineExceeded)
                )),
                Stop::Cancellation => assert!(result.expect_err("cancelled call").is_cancelled()),
            }
        }
    }

    // Cancellation must release admission as well as stop provider waiting.
    gate.release.notify_one();
    let description = provider
        .describe(v1::DescribeRequest {
            pool_alias: pool().pool_id,
        })
        .await
        .expect("call after cancellation");
    assert_eq!(description.authority_id, pool().authority_id);
}
