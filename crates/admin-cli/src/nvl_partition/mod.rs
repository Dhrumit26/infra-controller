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

mod recreate;
mod show;

use clap::Parser;

use crate::cfg::dispatch::Dispatch;

#[derive(Parser, Debug, Dispatch)]
pub(crate) enum Cmd {
    #[clap(about = "Display NvLink partition information")]
    Show(show::Args),
    #[clap(
        about = "Recreate a partition so it gets its logical partition's current multicast groups limit (disruptive)",
        long_about = "Recreate a partition so it gets its logical partition's current multicast \
groups limit (disruptive). The partition monitor removes the partition's GPUs from it and \
creates a new partition at the limit for its hosts' rack, or GPU chassis for hosts without a \
rack ID (see `logical-partition set-multicast-limit`). A partition spanning several racks gets \
the limit of the lowest rack ID that has one. Changing the limit of a rack that sorts after \
that one leaves the recreated partition's limit unchanged, while its GPUs still lose NVLink \
connectivity until the new partition is created; setting a limit on a rack that sorts before \
it changes the limit."
    )]
    Recreate(recreate::Args),
}
