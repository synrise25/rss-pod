package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultJobTimeout              = 30 * time.Minute
	DefaultJobFetchPollInterval    = 30 * time.Second
	MinimumJobFetchPollInterval    = 100 * time.Millisecond
	DefaultStorageOperationTimeout = 2 * time.Minute
)

type RuntimeConfig struct {
	HTTP     HTTPConfig     `yaml:"http"`
	Database DatabaseConfig `yaml:"database"`
	Jobs     JobsConfig     `yaml:"jobs"`
	Storage  StorageConfig  `yaml:"storage"`
}

type HTTPConfig struct {
	Listen           string `yaml:"listen"`
	ManagementListen string `yaml:"management_listen"`
	NoticeFile       string `yaml:"notice_file"`
}

func (c HTTPConfig) ManagementAddress() string {
	if strings.TrimSpace(c.ManagementListen) == "" {
		return "127.0.0.1:8081"
	}
	return c.ManagementListen
}

type DatabaseConfig struct {
	Type     string `yaml:"type"`
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	Name     string `yaml:"name"`
	User     string `yaml:"user"`
	Password string `yaml:"password"`
	SSLMode  string `yaml:"ssl_mode"`
}

func (c DatabaseConfig) URL() string {
	u := &url.URL{
		Scheme: "postgres",
		Host:   fmt.Sprintf("%s:%d", c.Host, c.Port),
		Path:   c.Name,
		User:   url.UserPassword(c.User, c.Password),
	}
	q := u.Query()
	q.Set("sslmode", c.SSLMode)
	u.RawQuery = q.Encode()
	return u.String()
}

type JobsConfig struct {
	Type              string                 `yaml:"type"`
	Timeout           string                 `yaml:"timeout"`
	FetchPollInterval string                 `yaml:"fetch_poll_interval"`
	Queues            map[string]QueueConfig `yaml:"queues"`
}

func (c JobsConfig) TimeoutDuration() (time.Duration, error) {
	return optionalDuration(c.Timeout, DefaultJobTimeout)
}

func (c JobsConfig) FetchPollIntervalDuration() (time.Duration, error) {
	duration, err := optionalDuration(c.FetchPollInterval, DefaultJobFetchPollInterval)
	if err != nil {
		return 0, err
	}
	// River's default fetch cooldown is 100 ms, and its poll interval may not
	// be shorter than that cooldown.
	if duration < MinimumJobFetchPollInterval {
		return 0, fmt.Errorf("must be at least %s", MinimumJobFetchPollInterval)
	}
	return duration, nil
}

type QueueConfig struct {
	Concurrency int `yaml:"concurrency"`
}

type StorageConfig struct {
	Type               string `yaml:"type"`
	Endpoint           string `yaml:"endpoint"`
	Region             string `yaml:"region"`
	AccessKey          string `yaml:"access_key"`
	SecretKey          string `yaml:"secret_key"`
	PrivateBucket      string `yaml:"private_bucket"`
	MediaBucket        string `yaml:"media_bucket"`
	ForcePathStyle     bool   `yaml:"force_path_style"`
	PublicMediaBaseURL string `yaml:"public_media_base_url"`
	Timeout            string `yaml:"timeout"`
}

func (c StorageConfig) TimeoutDuration() (time.Duration, error) {
	return optionalDuration(c.Timeout, DefaultStorageOperationTimeout)
}

func optionalDuration(value string, fallback time.Duration) (time.Duration, error) {
	if strings.TrimSpace(value) == "" {
		return fallback, nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 0, errors.New("must be a positive duration")
	}
	return duration, nil
}

func (c RuntimeConfig) validate() error {
	if c.HTTP.Listen == "" {
		return errors.New("runtime.http.listen must not be empty")
	}
	managementListen := c.HTTP.ManagementAddress()
	if err := validateLoopbackListen(managementListen); err != nil {
		return fmt.Errorf("runtime.http.management_listen: %w", err)
	}
	if managementListen == c.HTTP.Listen {
		return errors.New("runtime.http.listen and management_listen must be different")
	}
	if c.Database.Type != "postgres" || c.Database.Host == "" || c.Database.Port <= 0 || c.Database.Name == "" || c.Database.User == "" {
		return errors.New("runtime.database must contain a valid postgres connection")
	}
	if c.Jobs.Type != "river" {
		return errors.New("runtime.jobs.type must be river")
	}
	if _, err := c.Jobs.TimeoutDuration(); err != nil {
		return fmt.Errorf("runtime.jobs.timeout %w", err)
	}
	if _, err := c.Jobs.FetchPollIntervalDuration(); err != nil {
		return fmt.Errorf("runtime.jobs.fetch_poll_interval %w", err)
	}
	for name, queue := range c.Jobs.Queues {
		if queue.Concurrency < 1 {
			return fmt.Errorf("queue %q concurrency must be positive", name)
		}
	}
	if err := validateURL("runtime.storage.endpoint", c.Storage.Endpoint); err != nil {
		return err
	}
	if err := validateURL("runtime.storage.public_media_base_url", c.Storage.PublicMediaBaseURL); err != nil {
		return err
	}
	if c.Storage.PrivateBucket == "" || c.Storage.MediaBucket == "" {
		return errors.New("runtime.storage bucket names must not be empty")
	}
	if _, err := c.Storage.TimeoutDuration(); err != nil {
		return fmt.Errorf("runtime.storage.timeout %w", err)
	}
	return nil
}

func validateLoopbackListen(value string) error {
	host, port, err := net.SplitHostPort(value)
	if err != nil {
		return fmt.Errorf("must be a host:port address: %w", err)
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return errors.New("port must be between 1 and 65535")
	}
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return errors.New("must bind to a loopback address such as 127.0.0.1 or ::1")
	}
	return nil
}
