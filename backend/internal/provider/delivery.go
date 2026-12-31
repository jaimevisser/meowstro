package provider

// Delivery values for ContextDelivery.
const (
	DeliveryEveryTurn    = "every turn"    // passed to each CLI call (claude --append-system-prompt, grok --rules)
	DeliveryFirstMessage = "first message" // prepended to the first message of a session only (copilot, agy)
	DeliveryNone         = ""              // the adapter does not send the system prompt
)

// ContextDelivery says how the system context reaches the model for a provider protocol.
func ContextDelivery(protocol string) string {
	switch protocol {
	case "claude-headless", "grok-cli":
		return DeliveryEveryTurn
	case "copilot-cli", "agy-cli":
		return DeliveryFirstMessage
	}
	return DeliveryNone
}
