package config

import (
	"fmt"
	"strings"
	"time"
)

type MessagingConfig struct {
	StreamBuffer                                                    int
	GRPCAddr, PushAddr, EventsTopic, CommandsTopic, DLQTopic, Group string
	Brokers                                                         []string
	Timeout                                                         time.Duration
	Workers                                                         int
}

func loadMessaging() (MessagingConfig, error) {
	var c MessagingConfig
	for _, s := range []struct {
		name string
		out  *string
	}{{"GRPC_ADDR", &c.GRPCAddr}, {"PUSH_GRPC_ADDR", &c.PushAddr}, {"TRIP_EVENTS_TOPIC", &c.EventsTopic}, {"TRIP_COMMANDS_TOPIC", &c.CommandsTopic}, {"TRIP_COMMANDS_DLQ_TOPIC", &c.DLQTopic}, {"CONSUMER_GROUP", &c.Group}} {
		value, err := requiredString(s.name)
		if err != nil {
			return c, err
		}
		*s.out = value
	}
	brokers, err := requiredString("BROKER_BROKERS")
	if err != nil {
		return c, err
	}
	c.Brokers = strings.Split(brokers, ",")
	for i, b := range c.Brokers {
		c.Brokers[i] = strings.TrimSpace(b)
		if c.Brokers[i] == "" {
			return c, fmt.Errorf("BROKER_BROKERS contains an empty address")
		}
	}
	c.Timeout, err = requiredDuration("BROKER_REQUEST_TIMEOUT")
	if err != nil {
		return c, err
	}
	workers, err := requiredInt32("CONSUMER_WORKERS")
	if err != nil {
		return c, err
	}
	if workers <= 0 {
		return c, fmt.Errorf("CONSUMER_WORKERS must be positive")
	}
	c.Workers = int(workers)
	buffer, err := requiredInt32("POSITION_STREAM_BUFFER_SIZE")
	if err != nil {
		return c, err
	}
	if buffer <= 0 {
		return c, fmt.Errorf("POSITION_STREAM_BUFFER_SIZE must be positive")
	}
	c.StreamBuffer = int(buffer)
	return c, nil
}
