package cloudcontext

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	t "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/jmespath/go-jmespath"
)

// cloudArgs is the small set of command vectors rendered by cloud context operations.
type cloudArgs []string

func (a cloudArgs) value(key string) string {
	for i, v := range a {
		if v == key && i+1 < len(a) {
			return a[i+1]
		}
	}
	return ""
}

func (a cloudArgs) filters() []t.Filter {
	var result []t.Filter
	for _, arg := range a {
		if name, values, ok := strings.Cut(arg, ",Values="); ok && strings.HasPrefix(name, "Name=") {
			result = append(result, t.Filter{Name: aws.String(strings.TrimPrefix(name, "Name=")), Values: strings.Split(values, ",")})
		}
	}
	return result
}

func (a cloudArgs) profile() *t.IamInstanceProfileSpecification {
	v := a.value("--iam-instance-profile")
	if strings.HasPrefix(v, "Arn=") {
		return &t.IamInstanceProfileSpecification{Arn: aws.String(v[4:])}
	}
	if strings.HasPrefix(v, "Name=") {
		return &t.IamInstanceProfileSpecification{Name: aws.String(v[5:])}
	}
	return nil
}

func (a cloudArgs) file(key string) ([]byte, error) {
	path, ok := strings.CutPrefix(a.value(key), "file://")
	if !ok {
		return nil, fmt.Errorf("expected a file for %s", key)
	}
	return os.ReadFile(path)
}

func runCloudAPI(a cloudArgs) (string, error) {
	if len(a) < 2 {
		return "", fmt.Errorf("missing cloud operation")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	opts := a.configOptions()
	cfg, err := config.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return "", err
	}
	var result any
	switch a[0] {
	case "ec2":
		result, err = a.compute(ctx, ec2.NewFromConfig(cfg))
	case "iam":
		result, err = a.identity(ctx, iam.NewFromConfig(cfg))
	case "ssm":
		if a[1] != "get-parameter" {
			return "", fmt.Errorf("unexpected parameter operation")
		}
		result, err = ssm.NewFromConfig(cfg).GetParameter(ctx, &ssm.GetParameterInput{Name: aws.String(a.value("--name"))})
	default:
		return "", fmt.Errorf("unknown cloud service %s", a[0])
	}
	if err != nil {
		return "", fmt.Errorf("aws %s %s: %w", a[0], a[1], err)
	}
	return a.output(result)
}

func cloudText(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case bool:
		if x {
			return "True"
		}
		return "False"
	case []any:
		sep := "\t"
		var lines []string
		for _, item := range x {
			if _, ok := item.([]any); ok {
				sep = "\n"
			}
			lines = append(lines, cloudText(item))
		}
		return strings.Join(lines, sep)
	default:
		return fmt.Sprint(v)
	}
}

func (a cloudArgs) identity(ctx context.Context, c *iam.Client) (any, error) {
	role := aws.String(a.value("--role-name"))
	profile := aws.String(a.value("--instance-profile-name"))
	switch a[1] {
	case "get-role":
		return c.GetRole(ctx, &iam.GetRoleInput{RoleName: role})
	case "create-role":
		b, e := a.file("--assume-role-policy-document")
		if e != nil {
			return nil, e
		}
		return c.CreateRole(ctx, &iam.CreateRoleInput{RoleName: role, AssumeRolePolicyDocument: aws.String(string(b))})
	case "put-role-policy":
		b, e := a.file("--policy-document")
		if e != nil {
			return nil, e
		}
		return c.PutRolePolicy(ctx, &iam.PutRolePolicyInput{RoleName: role, PolicyName: aws.String(a.value("--policy-name")), PolicyDocument: aws.String(string(b))})
	case "get-instance-profile":
		return c.GetInstanceProfile(ctx, &iam.GetInstanceProfileInput{InstanceProfileName: profile})
	case "create-instance-profile":
		return c.CreateInstanceProfile(ctx, &iam.CreateInstanceProfileInput{InstanceProfileName: profile})
	case "add-role-to-instance-profile":
		return c.AddRoleToInstanceProfile(ctx, &iam.AddRoleToInstanceProfileInput{InstanceProfileName: profile, RoleName: role})
	}
	return nil, fmt.Errorf("unknown IAM operation %s", a[1])
}

func (a cloudArgs) compute(ctx context.Context, c *ec2.Client) (any, error) {
	id := aws.String(a.value("--instance-id"))
	var ids []string
	if v := a.value("--instance-ids"); v != "" {
		ids = []string{v}
	}
	switch a[1] {
	case "start-instances":
		return c.StartInstances(ctx, &ec2.StartInstancesInput{InstanceIds: ids})
	case "stop-instances":
		return c.StopInstances(ctx, &ec2.StopInstancesInput{InstanceIds: ids})
	case "wait":
		return a.waitForInstance(ctx, c, ids)
	case "describe-instances":
		return a.describeInstances(ctx, c, ids)
	case "describe-volumes", "describe-instance-attribute", "modify-instance-attribute":
		return a.attributes(ctx, c, id)
	default:
		return a.provision(ctx, c, id)
	}
}

func (a cloudArgs) waitForInstance(ctx context.Context, c *ec2.Client, ids []string) (any, error) {
	if len(a) < 3 {
		return nil, fmt.Errorf("missing wait condition")
	}
	input := &ec2.DescribeInstancesInput{InstanceIds: ids}
	if a[2] == "instance-running" {
		return nil, ec2.NewInstanceRunningWaiter(c).Wait(ctx, input, 10*time.Minute)
	}
	if a[2] == "instance-stopped" {
		return nil, ec2.NewInstanceStoppedWaiter(c).Wait(ctx, input, 10*time.Minute)
	}

	return nil, fmt.Errorf("unknown EC2 operation %s", a[1])
}

func (a cloudArgs) launch(ctx context.Context, c *ec2.Client) (any, error) {
	b, e := a.file("--user-data")
	if e != nil {
		return nil, e
	}
	disk := regexp.MustCompile("VolumeSize=([0-9]+),VolumeType=([^,]+),DeleteOnTermination=true").FindStringSubmatch(a.value("--block-device-mappings"))
	tags := regexp.MustCompile("Key=([^,]+),Value=([^}]+)").FindAllStringSubmatch(a.value("--tag-specifications"), -1)
	if len(disk) != 3 || len(tags) != 2 {
		return nil, fmt.Errorf("invalid cloud instance disk or tags")
	}
	size, e := strconv.ParseInt(disk[1], 10, 32)
	if e != nil {
		return nil, e
	}
	input := &ec2.RunInstancesInput{
		ImageId: aws.String(a.value("--image-id")), InstanceType: t.InstanceType(a.value("--instance-type")), MinCount: aws.Int32(1), MaxCount: aws.Int32(1),
		UserData: aws.String(base64.StdEncoding.EncodeToString(b)), IamInstanceProfile: a.profile(),
		BlockDeviceMappings: []t.BlockDeviceMapping{{DeviceName: aws.String("/dev/sda1"), Ebs: &t.EbsBlockDevice{VolumeSize: aws.Int32(int32(size)), VolumeType: t.VolumeType(disk[2]), DeleteOnTermination: aws.Bool(true)}}},
		MetadataOptions:     &t.InstanceMetadataOptionsRequest{HttpEndpoint: "enabled", HttpTokens: "required", HttpPutResponseHopLimit: aws.Int32(2)},
		TagSpecifications:   []t.TagSpecification{{ResourceType: "instance"}},
	}
	for _, tag := range tags {
		input.TagSpecifications[0].Tags = append(input.TagSpecifications[0].Tags, t.Tag{Key: aws.String(tag[1]), Value: aws.String(tag[2])})
	}
	if v := a.value("--security-group-ids"); v != "" {
		input.SecurityGroupIds = []string{v}
	}
	if v := a.value("--subnet-id"); v != "" {
		input.SubnetId = aws.String(v)
	}
	if v := a.value("--key-name"); v != "" {
		input.KeyName = aws.String(v)
	}
	return c.RunInstances(ctx, input)
}

func (a cloudArgs) provision(ctx context.Context, c *ec2.Client, id *string) (any, error) {
	switch a[1] {
	case "describe-iam-instance-profile-associations":
		return c.DescribeIamInstanceProfileAssociations(ctx, &ec2.DescribeIamInstanceProfileAssociationsInput{Filters: a.filters()})
	case "associate-iam-instance-profile":
		return c.AssociateIamInstanceProfile(ctx, &ec2.AssociateIamInstanceProfileInput{InstanceId: id, IamInstanceProfile: a.profile()})
	case "replace-iam-instance-profile-association":
		return c.ReplaceIamInstanceProfileAssociation(ctx, &ec2.ReplaceIamInstanceProfileAssociationInput{AssociationId: aws.String(a.value("--association-id")), IamInstanceProfile: a.profile()})
	case "create-security-group":
		return c.CreateSecurityGroup(ctx, &ec2.CreateSecurityGroupInput{GroupName: aws.String(a.value("--group-name")), Description: aws.String(a.value("--description"))})
	case "describe-security-groups":
		return c.DescribeSecurityGroups(ctx, &ec2.DescribeSecurityGroupsInput{GroupNames: []string{a.value("--group-names")}})
	case "authorize-security-group-ingress":
		port, e := strconv.ParseInt(a.value("--port"), 10, 32)
		if e != nil {
			return nil, e
		}
		return c.AuthorizeSecurityGroupIngress(ctx, &ec2.AuthorizeSecurityGroupIngressInput{GroupId: aws.String(a.value("--group-id")), IpProtocol: aws.String(a.value("--protocol")), FromPort: aws.Int32(int32(port)), ToPort: aws.Int32(int32(port)), CidrIp: aws.String(a.value("--cidr"))})
	case "run-instances":
		return a.launch(ctx, c)
	}
	return nil, fmt.Errorf("unknown EC2 operation %s", a[1])
}

func (a cloudArgs) attributes(ctx context.Context, c *ec2.Client, id *string) (any, error) {
	switch a[1] {
	case "describe-volumes":
		return c.DescribeVolumes(ctx, &ec2.DescribeVolumesInput{VolumeIds: []string{a.value("--volume-ids")}})
	case "describe-instance-attribute":
		return c.DescribeInstanceAttribute(ctx, &ec2.DescribeInstanceAttributeInput{InstanceId: id, Attribute: t.InstanceAttributeName(a.value("--attribute"))})
	case "modify-instance-attribute":
		for _, flag := range a {
			if flag == "--disable-api-stop" || flag == "--no-disable-api-stop" {
				return c.ModifyInstanceAttribute(ctx, &ec2.ModifyInstanceAttributeInput{InstanceId: id, DisableApiStop: &t.AttributeBooleanValue{Value: aws.Bool(flag == "--disable-api-stop")}})
			}
		}
	}
	return nil, fmt.Errorf("unknown attribute operation %s", a[1])
}

func (a cloudArgs) describeInstances(ctx context.Context, c *ec2.Client, ids []string) (any, error) {
	pages := ec2.NewDescribeInstancesPaginator(c, &ec2.DescribeInstancesInput{InstanceIds: ids, Filters: a.filters()})
	out := &ec2.DescribeInstancesOutput{}
	for pages.HasMorePages() {
		page, e := pages.NextPage(ctx)
		if e != nil {
			return nil, e
		}
		out.Reservations = append(out.Reservations, page.Reservations...)
	}
	return out, nil
}

func (a cloudArgs) output(result any) (string, error) {
	if a.value("--output") == "" {
		return "", nil
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	query := a.value("--query")
	if query == "" {
		return string(raw), nil
	}
	var data any
	if err = json.Unmarshal(raw, &data); err != nil {
		return "", err
	}
	v, err := jmespath.Search(query, data)
	if err != nil {
		return "", err
	}
	return cloudText(v), nil
}

func (a cloudArgs) configOptions() []func(*config.LoadOptions) error {
	var opts []func(*config.LoadOptions) error
	if v := a.value("--profile"); v != "" {
		opts = append(opts, config.WithSharedConfigProfile(v))
	}
	if v := a.value("--region"); v != "" {
		opts = append(opts, config.WithRegion(v))
	}
	return opts
}
