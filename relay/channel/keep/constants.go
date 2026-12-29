package keep

const ChannelName = "keep"

// ModelList 为空：透传渠道的模型名由管理员手填或从上游 /v1/models 拉取，不维护静态列表。
var ModelList = []string{}
