---
name: matvenus
description: 安装、配置和使用 MatVenus CLI，支持 macOS、Windows 和 Linux。用户询问平台有哪些工具、工具用途和价格，或要求登录、查询任务、提交计算、下载结果时使用。内置中文工具目录，可按名称或工具 ID 查找。
---

# MatVenus

## 1. 先判断用户需要什么

- 询问工具分类、名称、用途或区别时，直接查第 3 节，无需安装、登录或执行 CLI。
- 已知工具时，用目录中的完整 ID 查询。价格、实时可用性和参数以当前站点为准。
- 已有任务 ID 时，直接查第 6 节。查询、安装和登录不包含上传文件或提交计算。
- 在用户文件所在的环境运行 CLI。使用 `--json`，检查退出码和返回字段。无法运行命令时，说明哪些步骤尚未验证。

## 2. 安装与登录

1. 需要操作 CLI 时，先运行 `matvenus --json --version` 和 `matvenus --json --help`。使用 1.0.1 或更新的正式版。检查 `commands` 是否包含 `jobs validate` 且没有 `quotes create`。旧包不兼容新的任务接口。
2. 需要安装时检查 `node -v` 和 `npm -v`，使用 Node.js 18 或更高版本。支持 macOS 和 Linux 的 x64、arm64，以及 Windows x64。执行 `npm install -g @matwings/matvenus-cli`。Windows PowerShell 限制脚本时改用 npm.cmd。已安装兼容的正式版时直接复用。用户要求安装或升级时，使用上述命令获取 npm 默认正式版。
3. 安装后复查命令。若仍是旧版，macOS 或 Linux 用 `type -a matvenus`，Windows 用 `where.exe matvenus`。核对 `npm prefix -g` 下的 bin/matvenus 或 matvenus.cmd，优先使用已验证的完整路径。不要删除旧安装或自行提权。
4. 运行 `matvenus --json config show`。首次配置正式站或用户要求切换到新正式域名时，执行 `matvenus --json config set api-url https://open.matvenus.com`，再检查生效地址。保留用户已有站点，除非明确要求切换。地址仅含 HTTPS 域名，不加 /api 或 /v1。环境变量 MATVENUS_API_URL 优先于保存的配置，切换站点前核对凭据归属。
5. 只要求安装时，验证完版本和命令后结束。需要账号访问时，用 `matvenus --json auth status` 检查登录状态。需要登录时，让用户在自己的终端执行 `matvenus login` 并在浏览器确认。不要索取或展示密码、确认码、登录链接或 API Key。登录后按用户要求验证访问权限。

## 3. 内置工具目录

按开放平台工具页的 7 个分类收录 60 个工具。目录用于识别工具，不保证各站点全部启用。注意区分 Flash 与普通版，以及两个不同 ID 的 RFdiffusion3 条目。需求不明确时先说明区别。

### 结构预测与检索（17 个）

| 工具与用途 | Tool ID |
| --- | --- |
| VenusFold 蛋白结构预测 | `venusfold_protein_folding` |
| Chai-1 蛋白结构预测 | `chai1_protein_folding` |
| ImmuneBuilder 抗体结构预测 | `immunebuilder_structure_prediction` |
| Foldseek 蛋白结构检索 | `foldseek_structural_search` |
| AlphaFold2 / ParallelFold 结构预测 | `alphafold2_protein_folding` |
| NCBI BLAST 序列检索 | `blast_sequence_search` |
| ESMFold2 生物分子结构预测 | `esmfold2_protein_folding` |
| Protenix 生物分子结构预测 | `protenix_protein_folding` |
| VenusMine 结构引导蛋白挖掘 | `venusmine_protein_mining` |
| Boltz-2 结构与亲和力预测 | `boltz2_protein_folding` |
| ESMFold 蛋白结构预测 | `esmfold_protein_folding` |
| Mol-1 生物分子结构预测 | `mol1_structure_prediction` |
| ParaFold2 / AlphaFold3 结构预测 | `parafold2_protein_folding` |
| RoseTTAFold3 生物分子结构预测 | `rf3_protein_folding` |
| AlphaFold2-Flash 极速结构预测 | `alphafold2_flash_protein_folding` |
| ESMFold2-Flash 极速结构预测 | `esmfold2_flash_protein_folding` |
| VenusFold-Flash 极速结构预测 | `venusfold_flash_protein_folding` |

### 从头与序列设计（15 个）

| 工具与用途 | Tool ID |
| --- | --- |
| BindCraft 结合蛋白设计 | `bindcraft_binder_design` |
| RFdiffusion 蛋白骨架设计 | `rfdiffusion_protein_design` |
| RFD4-Proteina 条件设计 | `rfdiffusion4_protein_design` |
| BoltzGen 结合分子设计 | `boltzgen_protein_design` |
| mBER VHH 结合设计 | `mber_vhh_binder_design` |
| ProteinMPNN 蛋白逆折叠 | `proteinmpnn_sequence_design` |
| LigandMPNN 结构约束序列设计 | `ligandmpnn_sequence_design` |
| Rosetta 结构建模与评分 | `rosetta_protein_design` |
| RFdiffusion2 蛋白结构设计 | `rfdiffusion2_protein_design` |
| AntiBMPNN 抗体序列设计 | `antibmpnn_antibody_design` |
| IgGM 抗体设计 | `iggm_antibody_design` |
| RFdiffusion3 蛋白结构设计（RFD3） | `rfd3_protein_design` |
| BindCraft2 结合蛋白设计 | `bindcraft2_binder_design` |
| RFantibody 抗体从头设计 | `rfantibody_antibody_design` |
| RFdiffusion3 多模式结构预测与设计 | `rfdiffusion3_protein_design` |

### 分子对接（7 个）

| 工具与用途 | Tool ID |
| --- | --- |
| AutoDock Vina 小分子对接 | `autodock_vina_protein_ligand_docking` |
| AutoDock4-Zn 锌配位对接 | `autodock4_metal_docking` |
| DiffDock 蛋白–配体对接 | `diffdock_protein_ligand_docking` |
| ADCP 肽对接 | `adcp_peptide_docking` |
| ZDOCK 蛋白–蛋白对接 | `zdock_protein_protein_docking` |
| HDOCK 蛋白质对接 | `hdock_protein_protein_docking` |
| 对接结构预处理 | `docking_prep` |

### 突变与稳定性（6 个）

| 工具与用途 | Tool ID |
| --- | --- |
| ThermoMPNN 点突变稳定性预测 | `thermompnn_stability_prediction` |
| VenusREM 通用单点突变评分 | `venusrem_mutation_prediction` |
| FoldX 突变稳定性预测 | `foldx_ddg_prediction` |
| ALDE 主动学习辅助定向进化 | `alde_directed_evolution` |
| VenusPrime 多点突变预测 | `venusprime_multipoint_prediction` |
| VenusFSFP 少样本突变适应度预测 | `venusfsfp_few_shot_prediction` |

### 功能与可开发性（9 个）

| 工具与用途 | Tool ID |
| --- | --- |
| VenusX 功能残基预测 | `venusx_functional_residue_prediction` |
| VenusG 蛋白级功能与性质预测 | `venusg_protein_function_prediction` |
| 抗体序列自然度 | `antibody_naturalness` |
| 蛋白质理化与结构性质 | `predict_protein_properties` |
| AbEpiTope 抗体—抗原界面评分 | `abepitope_prediction` |
| GCAT-BCE 构象表位预测 | `gcat_bce_prediction` |
| SEMA 2.0 表位与 PTM 预测 | `sema2_prediction` |
| VenusVaccine 结构特征提取 | `venusvaccine_pdb_features` |
| VenusVaccine 疫苗抗原分类预测 | `venusvaccine_predict` |

### 相互作用与动力学（5 个）

| 工具与用途 | Tool ID |
| --- | --- |
| GROMACS 轨迹分析 | `gromacs_analysis` |
| GROMACS 小分子配体准备 | `gromacs_ligand_prep` |
| PLIP 非共价相互作用分析 | `plip_analyze_interactions` |
| OpenFE 小分子局部电荷计算 | `openfe_partial_charges` |
| OpenFE 相对结合自由能计算 | `openfe_quickrun` |

### 序列分析（1 个）

| 工具与用途 | Tool ID |
| --- | --- |
| 抗体序列编号 | `antibody_numbering` |

## 4. 按需查询工具

| 用户需求 | 最少查询 |
| --- | --- |
| 有哪些工具、工具做什么 | 直接查第 3 节 |
| 查询指定工具的价格或准备提交 | `matvenus --json tools show TOOL_ID` |
| 只查询参数且尚未取得定义 | `matvenus --json tools schema TOOL_ID` |
| 需要实时列表，或目录中找不到工具 | `matvenus --json tools list --limit 100` |

把 TOOL_ID 换成目录中的完整 ID。详情已含 `contract` 时，直接复用其中的文件字段、参数定义、限制和提交配置，跳过重复的 schema 查询。仅在需要更多结果且 `next_offset` 非空时继续分页。服务端选择工具版本。

## 5. 参数检查与提交

- 用户明确要求执行后，核对工具、输入、目标站点和执行模式 `execution_mode`。预览模式 `local_preview` 不产生实际计算结果。
- 从 `price` 读取当前价格。平台按提交时生效的价格计费，`initial_hold_amount` 是初始冻结金额，最终费用可能更高。无法保证用户指定的硬性预算时，在上传或提交前停下并说明。
- 用私有临时文件保存 JSON 请求，包含 `tool_id` 和 `parameters`，按需填写 `name` 和 `submission_profile`。不要传入 `quote_id`、`max_amount`、`tool_version`，即使值为 null。无需报价。
- 可选的 `matvenus --json jobs validate --input request.json` 仅检查 JSON，不上传附件、不创建任务、不冻结余额。即使退出码为 0，也要读取 `validation_status`。遇到 INVALID 先修正错误，PARTIAL 表示文件内容等仍待检查，VALID 表示当前检查通过。
- 直接提交命令为 `matvenus --json jobs submit --input request.json`。助手代为执行时在首次提交前为本次任务生成唯一键，使用 `matvenus --json jobs submit --input request.json --submission-key UNIQUE_KEY`，只提交一次并保存返回的 `id`。两条命令二选一。

## 6. 任务管理

| 操作 | 命令 |
| --- | --- |
| 最近任务 | `matvenus --json jobs list` |
| 任务详情 | `matvenus --json jobs show JOB_ID` |
| 等待任务 | `matvenus --json jobs wait JOB_ID --timeout 5m` |
| 查看结果 | `matvenus --json jobs result JOB_ID` |
| 按用户要求取消任务 | `matvenus --json jobs cancel JOB_ID` |

等待超时或中断只停止本地等待。使用原任务 ID 继续查询。取消后核对最终状态。只有 SUCCEEDED 表示成功，FAILED、CANCELLED、STOPPED 均需报告实际状态和原因。

## 7. 文件管理

- 优先复用 READY 文件的 ID。查询文件用 `matvenus --json files list` 或 `matvenus --json files show FILE_ID`。
- 单独上传用 `matvenus --json files upload PATH`。回执丢失时先查询文件列表。随任务上传时使用对应的 upload 占位符，并在同一次提交中追加 `--file PART=PATH`。
- 下载已有文件用 `matvenus --json files download FILE_ID --output PATH`。下载任务输出用 `matvenus --json jobs download JOB_ID --file-id FILE_ID --output PATH`，从该任务的 `output_files` 中选择 ID。避免覆盖已有文件，核对下载结果。

## 8. 异常与恢复

- CLI_NETWORK_ERROR 时检查地址、网络和 TLS，不绕过证书检查。DATABASE_UNAVAILABLE 时报告服务端错误及可用的请求 ID，避免反复登录。
- 没收到提交回执时，有任务 ID 就查原任务，否则先查最近任务。首次未提供提交键时不要自动重提，重复提交可能再次收费。
- 已提供键的请求仅可用同一站点、账号、提交键、原始输入和相同附件恢复。REQUEST_IN_PROGRESS 时等待 `retry_after_seconds`，IDEMPOTENCY_CONFLICT 时停止。丢失回执最多重试一次，仍不能确认就报告原键和请求 ID。
- 输出锁定、OUTPUT_DEBT_LOCKED 或 OUTPUT_SETTLEMENT_PENDING 时，说明欠费或结算状态。不要重建任务。结算不会恢复已过期或已删除的结果。

## 9. 交付结果

报告工具、任务 ID、实际状态、结果摘要和已保存路径。确认 `result_available` 后再获取结果。保存原始 JSON 时仅保存成功命令的完整输出，避免覆盖旧文件。结算后报告 `final_amount`、`currency` 和 `outstanding_amount`。仍在排队或运行时明确说明。确认无需恢复任务后清理临时请求文件。
