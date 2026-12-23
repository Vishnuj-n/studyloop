# Platform Support

Windows is the primary desktop target. macOS and Linux dependency setup scripts are also present. Platform-specific runtime libraries and build prerequisites must be checked on each target.

## Setup

See [Developer Onboarding](DEVELOPER_ONBOARDING.md) for Windows PowerShell and macOS/Linux shell setup. Run the corresponding script under `scripts/` to sync dependencies.

Windows uses DLLs for ONNX Runtime and sqlite-vec. The Windows extension implementation also has a no-CGO build path. Other platforms use their corresponding native libraries and toolchains.

Platform-specific code should use Go build constraints where appropriate.
