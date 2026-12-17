package mongodb

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/swisscom/backman/config"
	"github.com/swisscom/backman/log"
	"github.com/swisscom/backman/state"
)

type archiveDownloader interface {
	DownloadWithContext(context.Context, string) (io.ReadCloser, error)
}

func Restore(ctx context.Context, s3 archiveDownloader, service config.Service, target config.Service, objectPath string) error {
	state.RestoreQueue(service)

	// lock global mongodb mutex, only 1 backup of this service-type is allowed to run in parallel
	mongoMutex.Lock()
	defer mongoMutex.Unlock()

	filename := filepath.Base(objectPath)
	state.RestoreStart(service, filename)

	// prepare mongorestore command
	var command []string
	command = append(command, "mongorestore")
	command = append(command, "--uri")
	command = append(command, target.Binding.URI)
	command = append(command, "--gzip")
	command = append(command, "--archive")
	command = append(command, service.RestoreOptions...)

	// ssl/tls
	ssl := target.Binding.SSL
	if len(ssl.PEMKeyPath) > 0 || len(ssl.CACertPath) > 0 {
		command = append(command, "--ssl")
	}

	if len(ssl.PEMKeyPath) > 0 {
		command = append(command, "--sslPEMKeyFile="+ssl.PEMKeyPath)

		if len(ssl.PEMKeyPassword) > 0 {
			command = append(command, "--sslPEMKeyPassword="+ssl.PEMKeyPassword)
		}
	}

	if len(ssl.CACertPath) > 0 {
		command = append(command, "--sslCAFile="+ssl.CACertPath)
	}

	log.Debugf("restoring mongodb backup [%s] to service [%s]", objectPath, target.Name)
	cmd := exec.CommandContext(ctx, command[0], command[1:]...)

	downloadCtx, downloadCancel := context.WithCancel(ctx) // allows download to be cancelable, in case restore times out
	defer downloadCancel()                                 // cancel download in case Restore() exits before downloadWait is done

	// streaming from S3 for stdin
	reader, err := s3.DownloadWithContext(downloadCtx, objectPath)
	if err != nil {
		log.Errorf("could not download service backup [%s] from S3: %v", service.Name, err)
		state.RestoreFailure(service, filename)
		return err
	}
	defer reader.Close()
	cmd.Stdin = bufio.NewReader(reader)

	// print out stdout/stderr
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		log.Errorf("could not run mongorestore: %v", err)
		state.RestoreFailure(service, filename)
		return err
	}

	if err := cmd.Wait(); err != nil {
		state.RestoreFailure(service, filename)
		// check for timeout error
		if ctx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("mongorestore: timeout: %v", ctx.Err())
		}
		return fmt.Errorf("mongorestore: %v", err)
	}

	if err == nil {
		state.RestoreSuccess(service, filename)
	}
	return err
}
