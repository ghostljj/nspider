# nspider 发布流程

> 给维护者的操作手册：发新版照着走一遍即可，全部命令都在项目根目录执行。

## 一、版本号规则

Go 模块的版本号 = **git tag**（语义化版本 `vMAJOR.MINOR.PATCH`），不是写在提交信息里的。配合 Conventional Commits 提交风格：

| 提交内容 | 版本位 | 示例 |
|---|---|---|
| `fix:` 修 bug | patch +1 | v1.0.0 → v1.0.1 |
| `feat:` 新功能 | minor +1 | v1.0.0 → v1.1.0 |
| 破坏性变更（改签名/删 API） | major +1 | v1.x → v2.0.0 |

**破坏性变更特别注意**：主版本 ≥2 时模块路径必须加后缀：
- `go.mod` 模块路径改为 `github.com/ghostljj/nspider/v2`
- 所有 `import` 同步加 `/v2`
- 目录名不用改

## 二、日常发布（一条命令）

```sh
./scripts/release.sh v1.1.0        # v 前缀可省略，写 1.1.0 也行
```

上面这条命令依次完成：更新 `version.go` → 提交 `chore: release vX.Y.Z` → 打附注 tag → 推送 `main` 与 tag。

变体：

```sh
./scripts/release.sh v1.1.0 --no-push        # 只做本地提交与 tag，不推送
./scripts/release.sh v1.1.0 --release        # 推送后建 GitHub Release（说明由提交历史自动生成）
./scripts/release.sh v1.1.0 --release -n notes.md   # 用自定义说明文件
```

**脚本不打包任何产物**：Go 库直接由 tag 分发，`go get` 即可拉取，没有 zip 之类的附件。

脚本内置的保护（触发即退出，不会发布脏东西）：
- 版本号格式校验（必须 `vX.Y.Z`）
- 工作区有未提交改动时拒绝（version.go 除外）
- tag 已存在时拒绝（防止重复发布/降版）
- `version.go` 已是目标版本时跳过提交（幂等，可用来直接补 tag）
- `--no-push` 与 `--release` 同时给出时拒绝（Release 必须先推送）
- `--release` 前检查 `gh` 已安装、说明文件存在

## 三、发布后验证

```sh
# 查看已发布版本（走模块代理，新 tag 通常几分钟内可查）
go list -m -versions github.com/ghostljj/nspider

# 验证指定版本可解析（代理慢时可直连 GitHub 验证）
GOPROXY=direct go list -m github.com/ghostljj/nspider@v1.1.0
```

用户侧使用：

```sh
go get -u github.com/ghostljj/nspider           # 升级到最新
go get github.com/ghostljj/nspider@v1.1.0       # 锁定版本
```

代码内可读版本号：`nspider.Version`（由脚本自动维护，**不要手动改**）。

## 四、常见问题

**Q: `go list -m -versions` 查不到新 tag？**
模块代理有索引延迟，等几分钟重试；或先用 `GOPROXY=direct` 确认 tag 本身没问题。

**Q: push 报 `Repository not found`？**
远端仓库不存在（git 不能凭空创建）。本机 `gh` 已登录时一条命令搞定：
```sh
gh repo create nspider --public --source . --remote origin --push
```

**Q: 发错版本要撤销？**
tag 刚推上去还没人用：远端本地都删掉，修完重发：
```sh
git push origin :refs/tags/v1.1.0   # 删远端 tag
git tag -d v1.1.0                    # 删本地 tag
```
已经有人引用了就别删——再发一个 patch 版本修复。Go 模块代理对已获取的版本有缓存，删除 tag 无法撤回历史。

**Q: 想给版本写 Release 说明？**
加 `--release` 即可在推送后自动创建 Release，说明默认由提交历史生成；要自定义就给一个说明文件：
```sh
./scripts/release.sh v1.1.0 --release -n notes.md
```
若 Release 这一步失败（例如 `gh` 未登录），tag 其实已经推送成功，事后单独补即可：
```sh
gh release create v1.1.0 --generate-notes
```

## 五、本次（v1.0.0）已完成的一次性设置

- [x] GitHub 仓库创建（public）：https://github.com/ghostljj/nspider
- [x] 远端 `origin` 已配置，main 已推送
- [x] `version.go`（内嵌版本常量）与 `scripts/release.sh` 已入库
- [x] 首个 tag `v1.0.0` 已发布并经模块代理验证
