/*
 * SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
 * SPDX-License-Identifier: Apache-2.0
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

mod create;
mod delete;
mod set_multicast_limit;
mod show;

use clap::Parser;

use crate::cfg::dispatch::Dispatch;

#[derive(Parser, Debug, Dispatch)]
pub(crate) enum Cmd {
    #[clap(about = "Display logical partition information")]
    Show(show::Args),
    #[clap(about = "Create logical partition")]
    Create(create::Args),
    #[clap(about = "Delete logical partition")]
    Delete(delete::Args),
    #[clap(
        about = "Set the multicast groups limit for new physical partitions",
        long_about = "Set the multicast groups limit for new physical partitions of a logical \
partition on one rack, or on one GPU chassis for hosts without a rack ID. A host with a rack \
ID uses its rack's limit, never its chassis's; a host whose rack or chassis has no limit gets \
the default. A physical partition spanning several racks (a multi-rack NVLink domain) gets \
the limit of the lowest rack ID that has one, racks before chassis serials. Changing the \
limit of a rack that sorts after that one doesn't change it; setting a limit on a rack that \
sorts before it does. Running partitions keep their limit until recreated \
with `nvl-partition recreate`."
    )]
    SetMulticastLimit(set_multicast_limit::Args),
}
